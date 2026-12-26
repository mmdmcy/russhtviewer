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
	sock := strings.TrimSpace(os.Getenv(socketEnvVar))
	if sock == "" {
		sock = defaultSocket
	}
	return &tmuxClient{socket: sock}
}

func tmuxBin() string {
	return resolveProgram("tmux")
}

func detectCopyCommand() string {
	candidates := [][]string{
		{"pbcopy"},
		{"wl-copy"},
		{"xclip", "-in", "-selection", "clipboard"},
		{"xsel", "-bi"},
	}
	for _, cand := range candidates {
		path := resolveProgram(cand[0])
		if _, err := exec.LookPath(path); err == nil {
			if len(cand) == 1 {
				return path
			}
			return path + " " + strings.Join(cand[1:], " ")
		}
	}
	return ""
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
	cmd := exec.Command(tmuxBin(), t.args(args...)...)
	if t.socket != "" {
		cmd.Env = append(os.Environ(), socketEnvVar+"="+t.socket)
	}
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
	newArgs := []string{
		"new-session", "-d", "-s", sessionName,
		"-n", "viewer",
		"-x", "200", "-y", "50",
		"-P", "-F", "#{pane_id}",
	}
	if t.socket != "" {
		newArgs = append(newArgs, "-e", socketEnvVar+"="+t.socket)
	}
	newArgs = append(newArgs, exe, "__welcome")
	view, err := t.run(newArgs...)
	if err != nil {
		return fmt.Errorf("could not start a tmux session: %w", err)
	}
	width := strconv.Itoa(sidebarWidth)
	splitArgs := []string{
		"split-window", "-h", "-b", "-d",
		"-P", "-F", "#{pane_id}",
		"-l", width,
		"-t", view,
	}
	if t.socket != "" {
		splitArgs = append(splitArgs, "-e", socketEnvVar+"="+t.socket)
	}
	splitArgs = append(splitArgs, exe, "__sidebar")
	sidebar, err := t.run(splitArgs...)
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

	// Keep the socket name available to internal helper subcommands (__sidebar,
	// __welcome, __click, __wheel) spawned inside this isolated server.
	if t.socket != "" {
		_, _ = t.run("set-environment", "-g", socketEnvVar, t.socket)
	}

	// Fast Escape handling, OS clipboard copy (so Apple Terminal drag-copy
	// writes to macOS clipboard without OSC 52), and generous scrollback.
	t.setServerOption("escape-time", strconv.Itoa(escapeTimeMS))
	t.setServerOption("set-clipboard", "on")
	if copyCmd := detectCopyCommand(); copyCmd != "" {
		t.setServerOption("copy-command", copyCmd)
	}
	if cur, err := t.run("show-options", "-gv", "history-limit"); err == nil {
		if n, convErr := strconv.Atoi(cur); convErr != nil || n < minHistoryLimit {
			t.setOption("history-limit", strconv.Itoa(minHistoryLimit))
		}
	} else {
		t.setOption("history-limit", strconv.Itoa(minHistoryLimit))
	}

	// Pass every keyboard key straight through to the active pane so nested
	// tmux sessions keep Ctrl-b. Ctrl-] toggles focus between the sidebar and
	// the active device pane. Use emacs copy-mode so Esc always exits cleanly.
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
	isWelcome := "#{==:#{@russh_dev},}"
	hasCurrent := "#{!=:#{@russh_current},}"
	runShell := func(sub string) string {
		inner := quotedExe + " " + sub
		if t.socket != "" {
			inner = socketEnvVar + "=" + shellQuote(t.socket) + " " + inner
		}
		escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(inner)
		return fmt.Sprintf(`run-shell -b "%s"`, escaped)
	}
	clickCmd := runShell("__click '#{mouse_y}' '#{mouse_x}'")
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

	// Ctrl-] toggles focus between the sidebar (left) and the active device
	// pane (right) without clobbering Ctrl-b, Shift-Tab, or shell shortcuts.
	mustBind(
		"bind-key", "-T", "russh", "C-]",
		"if-shell", "-F", isSidebar,
		fmt.Sprintf("if-shell -F %q 'select-pane -R'", hasCurrent),
		"select-pane -L",
	)
	mustBind(
		"bind-key", "-T", "russh", "MouseDown1Pane",
		"if-shell", "-F", isSidebar,
		clickCmd,
		fmt.Sprintf("if-shell -F %q 'select-pane -L' 'select-pane -t = ; send-keys -M'", isWelcome),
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
			fmt.Sprintf("if-shell -F %q 'select-pane -L' %s", isWelcome, shellQuote(viewAction)),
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
		"if-shell -F '#{||:#{pane_in_mode},#{mouse_any_flag}}' 'send-keys -M' 'copy-mode -e -t = ; send-keys -t = -X -N 3 scroll-up'",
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

	// Start with focus in the sidebar so arrows, 1-9, Enter, and q work at once.
	_, _ = t.run("select-pane", "-t", sidebar)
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

func (t *tmuxClient) wakeSidebarPID(pidStr string) {
	pidStr = strings.TrimSpace(pidStr)
	if pidStr == "" {
		return
	}
	pid, err := strconv.Atoi(pidStr)
	if err != nil || pid <= 0 {
		return
	}
	notifySidebar(pid)
}

func (t *tmuxClient) wakeSidebar() {
	t.wakeSidebarPID(t.option("@russh_sidebar_pid"))
}

// sidebarState fetches @russh_current, @russh_scroll, and the sidebar pane's
// height in a single tmux round-trip instead of 4 sequential forks.
func (t *tmuxClient) sidebarState(sidebarPaneID string) (current string, scroll int, height int) {
	height = 24
	target := strings.TrimSpace(sidebarPaneID)
	if target == "" {
		target = sessionTarget()
	}
	out, err := t.run("display-message", "-p", "-t", target, "#{@russh_current}\t#{@russh_scroll}\t#{pane_height}")
	if err != nil {
		return "", 0, height
	}
	parts := strings.Split(out, "\t")
	if len(parts) >= 1 {
		current = parts[0]
	}
	if len(parts) >= 2 {
		if v, convErr := strconv.Atoi(strings.TrimSpace(parts[1])); convErr == nil {
			scroll = v
		}
	}
	if len(parts) >= 3 {
		if h, convErr := strconv.Atoi(strings.TrimSpace(parts[2])); convErr == nil && h >= 6 {
			height = h
		}
	}
	return current, scroll, height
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
		batch := make([]string, 0, 12)
		if currentLabel != "" {
			batch = append(batch, "set-option", "-t", sessionTarget(), "@russh_current", currentLabel, ";")
		}
		batch = append(batch,
			"select-pane", "-t", activeView.id, ";",
			"display-message", "-p", "-t", sessionTarget(), "#{@russh_sidebar_pid}",
		)
		pidStr, _ := t.run(batch...)
		t.wakeSidebarPID(pidStr)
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
		_, _ = t.run(
			"set-option", "-p", "-t", swapPaneID, "@russh_role", "view", ";",
			"set-option", "-p", "-t", swapPaneID, "@russh_dev", devKey, ";",
			"set-option", "-p", "-t", swapPaneID, "remain-on-exit", "on",
		)
	}

	// Batch swap, park/discard old pane, keep sidebar width, update options,
	// focus the new view, and read @russh_sidebar_pid in one tmux call.
	batch := []string{"swap-pane", "-d", "-s", swapPaneID, "-t", activeView.id, ";"}
	if activeView.dev == "" {
		batch = append(batch, "kill-pane", "-t", activeView.id, ";")
	} else {
		batch = append(batch, "rename-window", "-t", activeView.id, sanitizeWindowName(activeView.dev), ";")
	}
	batch = append(batch,
		"resize-pane", "-t", sidebar.id, "-x", strconv.Itoa(sidebarWidth), ";",
		"set-option", "-t", sessionTarget(), "@russh_view", swapPaneID, ";",
	)
	if currentLabel != "" {
		batch = append(batch, "set-option", "-t", sessionTarget(), "@russh_current", currentLabel, ";")
	}
	batch = append(batch,
		"select-pane", "-t", swapPaneID, ";",
		"display-message", "-p", "-t", sessionTarget(), "#{@russh_sidebar_pid}",
	)
	pidStr, err := t.run(batch...)
	if err != nil {
		return fmt.Errorf("could not switch pane to %s: %w", devKey, err)
	}
	t.wakeSidebarPID(pidStr)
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

func (t *tmuxClient) focusView() {
	if t.option("@russh_current") == "" {
		return
	}
	if _, activeView, _, err := t.findLayout(); err == nil && activeView.id != "" {
		_, _ = t.run("select-pane", "-t", activeView.id)
	}
}

func (t *tmuxClient) quit() {
	_, _ = t.run("kill-session", "-t", exactSession())
}

// closeViewPane closes a view pane whose shell exited cleanly. When it is the
// visible pane, another live view pane is swapped in; if none remain, the
// whole viewer session closes cleanly back to the terminal.
func (t *tmuxClient) closeViewPane(paneID string) {
	sidebar, activeView, all, err := t.findLayout()
	if err != nil {
		t.quit()
		return
	}
	if paneID == "" {
		paneID = activeView.id
	}
	if paneID != activeView.id {
		_, _ = t.run("kill-pane", "-t", paneID)
		return
	}
	var other *paneInfo
	for i := range all {
		p := &all[i]
		if p.role == "view" && p.id != paneID && p.dev != "" && !p.dead {
			other = p
			break
		}
	}
	if other == nil {
		t.quit()
		return
	}
	label := strings.TrimPrefix(other.dev, "desktop:")
	if _, err := t.run(
		"swap-pane", "-d", "-s", other.id, "-t", activeView.id, ";",
		"resize-pane", "-t", sidebar.id, "-x", strconv.Itoa(sidebarWidth), ";",
		"set-option", "-t", sessionTarget(), "@russh_view", other.id, ";",
		"set-option", "-t", sessionTarget(), "@russh_current", label, ";",
		"select-pane", "-t", other.id,
	); err != nil {
		t.quit()
		return
	}
	t.wakeSidebar()
	_, _ = t.run("kill-pane", "-t", activeView.id)
}

func (t *tmuxClient) sessionHealthy() bool {
	if !t.ok("has-session", "-t", exactSession()) {
		return false
	}
	sidebar, _, _, err := t.findLayout()
	if err != nil || sidebar.id == "" || sidebar.dead {
		return false
	}
	return true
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
	if !t.sessionHealthy() {
		if t.ok("has-session", "-t", exactSession()) {
			_, _ = t.run("kill-session", "-t", exactSession())
		}
		if err := t.build(thisProgram()); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	cmd := exec.Command(tmuxBin(), t.args("attach-session", "-t", exactSession())...)
	// Attach cleanly to our isolated tmux socket even if launched inside
	// another tmux session (never hijack an outer multiplexer).
	cmd.Env = stripTmuxEnv(os.Environ())
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return 1
	}
	return 0
}
