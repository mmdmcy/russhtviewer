package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const (
	minHistoryLimit = 10000
	escapeTimeMS    = 10
)

type tmuxClient struct {
	socket string
}

func defaultTmux() *tmuxClient {
	return &tmuxClient{}
}

func (t *tmuxClient) args(rest ...string) []string {
	if t.socket != "" {
		out := make([]string, 0, len(rest)+2)
		out = append(out, "-L", t.socket)
		out = append(out, rest...)
		return out
	}
	return rest
}

func (t *tmuxClient) run(args ...string) (string, error) {
	cmd := exec.Command("tmux", t.args(args...)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := firstLine(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("tmux %s: %s", args[0], msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func (t *tmuxClient) ok(args ...string) bool {
	_, err := t.run(args...)
	return err == nil
}

func sessionTarget() string {
	return "=" + sessionName + ":"
}

func exactSession() string {
	return "=" + sessionName
}

func (t *tmuxClient) option(name string) string {
	val, err := t.run("show-options", "-qv", "-t", sessionTarget(), name)
	if err != nil {
		return ""
	}
	return val
}

func (t *tmuxClient) setOption(name, value string) {
	_, _ = t.run("set-option", "-t", sessionTarget(), name, value)
}

func (t *tmuxClient) setServerOption(name, value string) {
	_, _ = t.run("set-option", "-s", name, value)
}

func (t *tmuxClient) setPaneOption(paneID, name, value string) {
	_, _ = t.run("set-option", "-p", "-t", paneID, name, value)
}

type paneInfo struct {
	id       string
	windowID string
	role     string
	dev      string
	dead     bool
	pid      int
}

func (t *tmuxClient) listPanes() ([]paneInfo, error) {
	out, err := t.run(
		"list-panes", "-s", "-t", exactSession(),
		"-F", "#{pane_id}\t#{window_id}\t#{@russh_role}\t#{@russh_dev}\t#{pane_dead}\t#{pane_pid}",
	)
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	lines := strings.Split(out, "\n")
	panes := make([]paneInfo, 0, len(lines))
	for _, line := range lines {
		fields := strings.Split(line, "\t")
		if len(fields) < 6 {
			continue
		}
		pid, _ := strconv.Atoi(fields[5])
		panes = append(panes, paneInfo{
			id:       fields[0],
			windowID: fields[1],
			role:     fields[2],
			dev:      fields[3],
			dead:     fields[4] == "1",
			pid:      pid,
		})
	}
	return panes, nil
}

func thisProgram() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return "russhtviewer"
	}
	return exe
}

func sanitizeWindowName(label string) string {
	var b strings.Builder
	b.WriteString("dev-")
	for i := 0; i < len(label); i++ {
		c := label[i]
		isOK := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '-' || c == '_'
		if isOK {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// build creates the viewer tmux session with a fixed sidebar on the left and
// a persistent view slot on the right.
func (t *tmuxClient) build(exe string) error {
	view, err := t.run(
		"new-session", "-d", "-s", sessionName,
		"-n", "viewer",
		"-x", "200", "-y", "50",
		"-P", "-F", "#{pane_id}",
		exe, "__welcome",
	)
	if err != nil {
		return fmt.Errorf("could not start a tmux session: %w", err)
	}
	width := strconv.Itoa(sidebarWidth)
	sidebar, err := t.run(
		"split-window", "-h", "-b", "-d",
		"-P", "-F", "#{pane_id}",
		"-l", width,
		"-t", view,
		exe, "__sidebar",
	)
	if err != nil {
		return fmt.Errorf("could not split the tmux window: %w", err)
	}

	t.setOption("@russh_view", view)
	t.setOption("@russh_sidebar", sidebar)
	t.setOption("@russh_current", "")
	t.setOption("@russh_scroll", "0")
	t.setOption("@russh_error", "")
	t.setPaneOption(sidebar, "@russh_role", "sidebar")
	t.setPaneOption(view, "@russh_role", "view")
	t.setPaneOption(view, "@russh_dev", "")
	t.setPaneOption(view, "remain-on-exit", "on")

	// Fast Escape handling and generous scrollback.
	t.setServerOption("escape-time", strconv.Itoa(escapeTimeMS))
	if cur, err := t.run("show-options", "-gv", "history-limit"); err == nil {
		if n, convErr := strconv.Atoi(cur); convErr != nil || n < minHistoryLimit {
			t.setOption("history-limit", strconv.Itoa(minHistoryLimit))
		}
	} else {
		t.setOption("history-limit", strconv.Itoa(minHistoryLimit))
	}

	// Pass every keyboard key straight through to the active pane so nested
	// tmux sessions keep Ctrl-b. Use emacs copy-mode on this session so Esc
	// always exits copy-mode cleanly without altering global key tables.
	for _, opt := range [][2]string{
		{"prefix", "None"},
		{"prefix2", "None"},
		{"key-table", "russh"},
		{"status", "off"},
		{"mouse", "on"},
		{"mode-keys", "emacs"},
		{"pane-border-lines", "single"},
	} {
		t.setOption(opt[0], opt[1])
	}

	_, _ = t.run(
		"set-hook", "-t", sessionTarget(),
		"window-resized",
		fmt.Sprintf("resize-pane -t %s -x %s", sidebar, width),
	)

	quotedExe := shellQuote(exe)
	isSidebar := "#{==:#{@russh_role},sidebar}"
	runShell := func(sub string) string {
		inner := quotedExe + " " + sub
		escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(inner)
		return fmt.Sprintf(`run-shell -b "%s"`, escaped)
	}
	clickCmd := runShell("__click '#{mouse_y}'")
	wheelUpCmd := runShell("__wheel up")
	wheelDownCmd := runShell("__wheel down")

	var bindErr error
	mustBind := func(args ...string) {
		if bindErr != nil {
			return
		}
		if _, err := t.run(args...); err != nil {
			bindErr = err
		}
	}

	mustBind(
		"bind-key", "-T", "russh", "MouseDown1Pane",
		"if-shell", "-F", isSidebar,
		clickCmd,
		"select-pane -t = ; send-keys -M",
	)
	for _, ev := range []string{"DoubleClick1Pane", "TripleClick1Pane"} {
		viewAction := "select-pane -t = ; if-shell -F '#{||:#{pane_in_mode},#{mouse_any_flag}}' 'send-keys -M' 'copy-mode -H ; send-keys -X select-word ; run-shell -d 0.3 ; send-keys -X copy-pipe-and-cancel'"
		if ev == "TripleClick1Pane" {
			viewAction = "select-pane -t = ; if-shell -F '#{||:#{pane_in_mode},#{mouse_any_flag}}' 'send-keys -M' 'copy-mode -H ; send-keys -X select-line ; run-shell -d 0.3 ; send-keys -X copy-pipe-and-cancel'"
		}
		mustBind(
			"bind-key", "-T", "russh", ev,
			"if-shell", "-F", isSidebar,
			clickCmd,
			viewAction,
		)
	}
	mustBind(
		"bind-key", "-T", "russh", "MouseDrag1Pane",
		"if-shell", "-F", isSidebar,
		"select-pane -t =",
		"if-shell -F '#{||:#{pane_in_mode},#{mouse_any_flag}}' 'send-keys -M' 'copy-mode -M'",
	)
	mustBind(
		"bind-key", "-T", "russh", "WheelUpPane",
		"if-shell", "-F", isSidebar,
		wheelUpCmd,
		"if-shell -F '#{||:#{pane_in_mode},#{mouse_any_flag}}' 'send-keys -M' 'copy-mode -e -t = ; send-keys -M'",
	)
	mustBind(
		"bind-key", "-T", "russh", "WheelDownPane",
		"if-shell", "-F", isSidebar,
		wheelDownCmd,
		"if-shell -F '#{||:#{pane_in_mode},#{mouse_any_flag}}' 'send-keys -M'",
	)
	if bindErr != nil {
		return fmt.Errorf("could not bind mouse controls: %w", bindErr)
	}

	_, _ = t.run("select-pane", "-t", view)
	return nil
}

func (t *tmuxClient) findLayout() (sidebar paneInfo, activeView paneInfo, all []paneInfo, err error) {
	all, err = t.listPanes()
	if err != nil {
		return sidebar, activeView, nil, err
	}
	for _, p := range all {
		if p.role == "sidebar" {
			sidebar = p
			break
		}
	}
	if sidebar.id == "" {
		return sidebar, activeView, all, fmt.Errorf("sidebar pane not found in session %s", sessionName)
	}
	for _, p := range all {
		if p.windowID == sidebar.windowID && p.id != sidebar.id {
			activeView = p
			break
		}
	}
	if activeView.id == "" {
		return sidebar, activeView, all, fmt.Errorf("view pane not found in session %s", sessionName)
	}
	return sidebar, activeView, all, nil
}

func (t *tmuxClient) wakeSidebar() {
	pidStr := t.option("@russh_sidebar_pid")
	if pidStr == "" {
		return
	}
	pid, err := strconv.Atoi(pidStr)
	if err != nil || pid <= 0 {
		return
	}
	notifySidebar(pid)
}

func (t *tmuxClient) swapIntoView(exe string, devKey string, subcmd string, arg string, currentLabel string) error {
	sidebar, activeView, all, err := t.findLayout()
	if err != nil {
		return err
	}

	var target *paneInfo
	for i := range all {
		if all[i].dev == devKey {
			target = &all[i]
			break
		}
	}

	// Already visible in the viewer window.
	if target != nil && target.id == activeView.id {
		if target.dead {
			_, err = t.run("respawn-pane", "-k", "-t", activeView.id, exe, subcmd, arg)
			if err != nil {
				return err
			}
			t.setPaneOption(activeView.id, "remain-on-exit", "on")
		}
		if currentLabel != "" {
			t.setOption("@russh_current", currentLabel)
		}
		_, _ = t.run("select-pane", "-t", activeView.id)
		t.wakeSidebar()
		return nil
	}

	// If an existing background pane died, clean it up before creating a new one.
	if target != nil && target.dead {
		_, _ = t.run("kill-pane", "-t", target.id)
		target = nil
	}

	var swapPaneID string
	if target != nil {
		swapPaneID = target.id
	} else {
		swapPaneID, err = t.run(
			"new-window", "-d", "-t", sessionTarget(),
			"-n", sanitizeWindowName(devKey),
			"-P", "-F", "#{pane_id}",
			exe, subcmd, arg,
		)
		if err != nil {
			return fmt.Errorf("could not create pane for %s: %w", devKey, err)
		}
		t.setPaneOption(swapPaneID, "@russh_role", "view")
		t.setPaneOption(swapPaneID, "@russh_dev", devKey)
		t.setPaneOption(swapPaneID, "remain-on-exit", "on")
	}

	if _, err := t.run("swap-pane", "-d", "-s", swapPaneID, "-t", activeView.id); err != nil {
		return fmt.Errorf("could not switch pane to %s: %w", devKey, err)
	}
	// Discard the initial welcome pane once the first real pane replaces it.
	if activeView.dev == "" {
		_, _ = t.run("kill-pane", "-t", activeView.id)
	}
	_, _ = t.run("resize-pane", "-t", sidebar.id, "-x", strconv.Itoa(sidebarWidth))
	t.setOption("@russh_view", swapPaneID)
	if currentLabel != "" {
		t.setOption("@russh_current", currentLabel)
	}
	_, _ = t.run("select-pane", "-t", swapPaneID)
	t.wakeSidebar()
	return nil
}

// selectDevice switches the visible view pane to device, keeping every other
// device's shell running alive in its own hidden tmux window.
func (t *tmuxClient) selectDevice(exe, device string) int {
	if !plain(device) {
		return 2
	}
	if err := t.swapIntoView(exe, device, "__connect", device, device); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// openDesktop swaps in a desktop pane for device without killing its shell.
func (t *tmuxClient) openDesktop(exe, device string) int {
	if !plain(device) || device == "here" {
		return 1
	}
	if err := t.swapIntoView(exe, "desktop:"+device, "__desktop", device, device); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func (t *tmuxClient) focusSidebar() {
	if id := t.option("@russh_sidebar"); id != "" {
		_, _ = t.run("select-pane", "-t", id)
	}
}

func (t *tmuxClient) sidebarHeight() int {
	id := t.option("@russh_sidebar")
	if id == "" {
		return 24
	}
	out, err := t.run("display-message", "-p", "-t", id, "#{pane_height}")
	if err != nil {
		return 24
	}
	h, err := strconv.Atoi(out)
	if err != nil || h < 6 {
		return 24
	}
	return h
}

func openViewer() int {
	t := defaultTmux()
	if !t.ok("-V") {
		fmt.Fprintln(os.Stderr, "russhtviewer needs tmux (apt install tmux, brew install tmux)")
		return 1
	}
	if !t.ok("has-session", "-t", exactSession()) {
		if err := t.build(thisProgram()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	verb := "attach-session"
	if os.Getenv("TMUX") != "" {
		verb = "switch-client"
	}
	cmd := exec.Command("tmux", verb, "-t", exactSession())
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return 1
	}
	return 0
}
