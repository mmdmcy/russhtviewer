package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	refreshInterval = 60 * time.Second
	wheelStep       = 3
	escReadTimeout  = 100 * time.Millisecond
)

type keyKind int

const (
	keyNone keyKind = iota
	keyChar
	keyUp
	keyDown
	keyLeft
	keyRight
	keyHome
	keyEnd
	keyEnter
	keyPgUp
	keyPgDn
	keyEsc
	keyCtrlC
)

type uiKey struct {
	kind keyKind
	ch   byte
}

func visibleDeviceRows(paneHeight, footerLines int) int {
	avail := paneHeight - headerRows - footerLines
	if avail < 1 {
		return 1
	}
	return avail
}

func maxScrollOffset(total, visible int) int {
	if total <= visible {
		return 0
	}
	return total - visible
}

func clampScroll(scroll, total, visible int) int {
	maxOff := maxScrollOffset(total, visible)
	if scroll < 0 {
		return 0
	}
	if scroll > maxOff {
		return maxOff
	}
	return scroll
}

func ensureVisible(cursor, scroll, total, visible int) int {
	if cursor < scroll {
		scroll = cursor
	} else if cursor >= scroll+visible {
		scroll = cursor - visible + 1
	}
	return clampScroll(scroll, total, visible)
}

func deviceAtRow(list []Device, scroll, visible, y int) (Device, int, bool) {
	if y < headerRows || y >= headerRows+visible {
		return Device{}, -1, false
	}
	idx := scroll + (y - headerRows)
	if idx < 0 || idx >= len(list) {
		return Device{}, -1, false
	}
	return list[idx], idx, true
}

func truncateRunes(s string, maxLen int) string {
	if maxLen <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxLen-1 && maxLen > 1 {
			b.WriteRune('~')
			break
		}
		if count >= maxLen {
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}

func footerLineCount(hasError, hasMoreBelow bool) int {
	// blank + 2 help lines = 3; plus optional scroll indicator and error line.
	n := 3
	if hasMoreBelow {
		n++
	}
	if hasError {
		n++
	}
	return n
}

func renderSidebar(list []Device, current string, cursor, scroll, height int, loading bool, errMsg string) string {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J\x1b[1m devices\x1b[0m")
	if loading {
		b.WriteString(" \x1b[2m(checking)\x1b[0m")
	}
	b.WriteString("\r\n")

	errMsg = firstLine(errMsg)
	hasError := errMsg != ""
	// Estimate visible rows with worst-case indicator to prevent overflow.
	visible := visibleDeviceRows(height, footerLineCount(hasError, len(list) > height-headerRows-3))
	scroll = clampScroll(scroll, len(list), visible)

	if scroll > 0 {
		b.WriteString("\x1b[2m ▲ more\x1b[0m\r\n")
	} else {
		b.WriteString("\r\n")
	}

	end := scroll + visible
	if end > len(list) {
		end = len(list)
	}
	maxName := sidebarWidth - 5
	for i := scroll; i < end; i++ {
		d := list[i]
		dot := "\x1b[33m•\x1b[0m"
		switch d.State {
		case "online":
			dot = "\x1b[32m●\x1b[0m"
		case "offline":
			dot = "\x1b[2m○\x1b[0m"
		}
		name := truncateRunes(d.Name, maxName)
		marker := " "
		if i == cursor {
			marker = ">"
		}
		if d.Name == current {
			fmt.Fprintf(&b, "%s%s \x1b[7m%s\x1b[0m\r\n", marker, dot, name)
		} else if i == cursor {
			fmt.Fprintf(&b, "%s%s \x1b[4m%s\x1b[0m\r\n", marker, dot, name)
		} else {
			fmt.Fprintf(&b, "%s%s %s\r\n", marker, dot, name)
		}
	}

	if end < len(list) {
		b.WriteString("\x1b[2m ▼ more\x1b[0m\r\n")
	}
	if hasError {
		fmt.Fprintf(&b, "\x1b[31m! %s\x1b[0m\r\n", truncateRunes(errMsg, sidebarWidth-3))
	}
	b.WriteString("\r\n\x1b[2m ↑↓+↵ 1-9 ^] menu\r\n d desk r ref q quit\x1b[0m")
	return b.String()
}

func sidebarQuitHit(listLen, scroll, visible int, hasError bool, y, x int) bool {
	end := scroll + visible
	if end > listLen {
		end = listLen
	}
	row := headerRows + (end - scroll)
	if end < listLen {
		row++
	}
	if hasError {
		row++
	}
	// Blank line + first help line (" ↑↓+↵ 1-9 ^] menu") precede " d desk r ref q quit".
	quitRow := row + 2
	return y == quitRow && x >= 13
}

func shouldCloseOnExit(isLocal bool, code int) bool {
	if isLocal {
		return code >= 0 && code != 127
	}
	return code == 0
}

func (t *tmuxClient) clickAt(exe, yStr, xStr string) int {
	y, err := strconv.Atoi(strings.TrimSpace(yStr))
	if err != nil || y < 0 {
		return 2
	}
	x := -1
	if strings.TrimSpace(xStr) != "" {
		if parsed, convErr := strconv.Atoi(strings.TrimSpace(xStr)); convErr == nil {
			x = parsed
		}
	}
	list := decodeDevices(t.option("@russh_list"))
	scroll, _ := strconv.Atoi(t.option("@russh_scroll"))
	errMsg := t.option("@russh_error")
	height := t.sidebarHeight()
	visible := visibleDeviceRows(height, footerLineCount(errMsg != "", len(list) > height-headerRows-3))
	scroll = clampScroll(scroll, len(list), visible)

	if x >= 0 && sidebarQuitHit(len(list), scroll, visible, errMsg != "", y, x) {
		t.quit()
		return 0
	}

	dev, _, ok := deviceAtRow(list, scroll, visible, y)
	if !ok {
		t.focusSidebar()
		return 0
	}
	return t.selectDevice(exe, dev.Name)
}

func (t *tmuxClient) wheelScroll(dir string) int {
	list := decodeDevices(t.option("@russh_list"))
	scroll, _ := strconv.Atoi(t.option("@russh_scroll"))
	errMsg := t.option("@russh_error")
	height := t.sidebarHeight()
	visible := visibleDeviceRows(height, footerLineCount(errMsg != "", len(list) > height-headerRows-3))
	switch dir {
	case "up":
		scroll -= wheelStep
	case "down":
		scroll += wheelStep
	default:
		return 2
	}
	scroll = clampScroll(scroll, len(list), visible)
	t.setOption("@russh_scroll", strconv.Itoa(scroll))
	t.wakeSidebar()
	return 0
}

func setRawTTY() {
	stty := exec.Command("stty", "-icanon", "-echo", "-isig", "min", "1", "time", "0")
	stty.Stdin = os.Stdin
	_ = stty.Run()
}

func restoreTTY() {
	restore := exec.Command("stty", "sane")
	restore.Stdin = os.Stdin
	_ = restore.Run()
}

func parseCSI(params string, final byte) uiKey {
	// Discard private/mouse sequences such as SGR mouse (\x1b[<...M) cleanly.
	if strings.HasPrefix(params, "<") || strings.HasPrefix(params, "?") {
		return uiKey{}
	}
	switch final {
	case 'A':
		return uiKey{kind: keyUp}
	case 'B':
		return uiKey{kind: keyDown}
	case 'C':
		return uiKey{kind: keyRight}
	case 'D':
		return uiKey{kind: keyLeft}
	case 'H':
		return uiKey{kind: keyHome}
	case 'F':
		return uiKey{kind: keyEnd}
	case '~':
		code := params
		if idx := strings.IndexByte(code, ';'); idx >= 0 {
			code = code[:idx]
		}
		switch code {
		case "1", "7":
			return uiKey{kind: keyHome}
		case "4", "8":
			return uiKey{kind: keyEnd}
		case "5":
			return uiKey{kind: keyPgUp}
		case "6":
			return uiKey{kind: keyPgDn}
		}
	}
	return uiKey{}
}

func readKeysFrom(r io.Reader, escTimeout time.Duration, out chan<- uiKey) {
	raw := make(chan byte, 64)
	go func() {
		defer close(raw)
		buf := make([]byte, 1)
		for {
			n, err := r.Read(buf)
			if n == 1 {
				raw <- buf[0]
			}
			if err != nil {
				return
			}
		}
	}()

	nextByte := func(timeout time.Duration) (byte, bool) {
		select {
		case b, ok := <-raw:
			return b, ok
		case <-time.After(timeout):
			return 0, false
		}
	}

	for b := range raw {
		switch b {
		case 0x03:
			out <- uiKey{kind: keyCtrlC}
		case '\r', '\n':
			out <- uiKey{kind: keyEnter}
		case 0x1b:
			b2, ok := nextByte(escTimeout)
			if !ok {
				out <- uiKey{kind: keyEsc}
				continue
			}
			switch b2 {
			case '[':
				// Consume the entire CSI sequence (params/intermediates + final byte)
				// so unknown sequences (e.g. SGR mouse, focus, paste) never leak chars.
				var params strings.Builder
				var final byte
				for i := 0; i < 32; i++ {
					nb, ok := nextByte(escTimeout)
					if !ok {
						break
					}
					if nb >= 0x40 && nb <= 0x7e {
						final = nb
						break
					}
					params.WriteByte(nb)
				}
				if final != 0 {
					if k := parseCSI(params.String(), final); k.kind != keyNone {
						out <- k
					}
				}
			case 'O':
				// SS3 application cursor mode (Apple Terminal / tmux smkx).
				b3, ok := nextByte(escTimeout)
				if !ok {
					continue
				}
				switch b3 {
				case 'A':
					out <- uiKey{kind: keyUp}
				case 'B':
					out <- uiKey{kind: keyDown}
				case 'C':
					out <- uiKey{kind: keyRight}
				case 'D':
					out <- uiKey{kind: keyLeft}
				case 'H':
					out <- uiKey{kind: keyHome}
				case 'F':
					out <- uiKey{kind: keyEnd}
				case 'M':
					out <- uiKey{kind: keyEnter}
				}
			}
		default:
			out <- uiKey{kind: keyChar, ch: b}
		}
	}
	close(out)
}

func readKeys(out chan<- uiKey) {
	readKeysFrom(os.Stdin, escReadTimeout, out)
}

func runSidebar() int {
	setRawTTY()
	_, _ = os.Stdout.WriteString("\x1b[?25l")
	defer func() {
		_, _ = os.Stdout.WriteString("\x1b[?25h")
		restoreTTY()
	}()

	t := defaultTmux()
	exe := thisProgram()
	t.setOption("@russh_sidebar_pid", strconv.Itoa(os.Getpid()))
	sidebarPaneID := os.Getenv("TMUX_PANE")
	if sidebarPaneID == "" {
		sidebarPaneID = t.option("@russh_sidebar")
	}
	wake := subscribeWake()

	s := loadSettings()
	keys := make(chan uiKey, 32)
	go readKeys(keys)

	type refreshResult struct {
		devices []Device
		err     error
	}

	selfHost := localHostName()
	here := Device{Name: "here", State: "online"}
	list := []Device{here}
	errMsg := ""
	cursor := 0
	scroll := 0
	loading := false
	refreshCh := make(chan refreshResult, 1)
	lastRender := ""
	lastRefresh := time.Time{}

	startRefresh := func() {
		if loading {
			return
		}
		loading = true
		go func() {
			found, err := loadDevices(s)
			refreshCh <- refreshResult{devices: found, err: err}
		}()
	}

	draw := func() {
		current, rawScroll, height := t.sidebarState(sidebarPaneID)
		scroll = rawScroll
		visible := visibleDeviceRows(height, footerLineCount(errMsg != "", len(list) > height-headerRows-3))
		if cursor >= len(list) {
			cursor = len(list) - 1
		}
		if cursor < 0 {
			cursor = 0
		}
		scroll = clampScroll(scroll, len(list), visible)
		frame := renderSidebar(list, current, cursor, scroll, height, loading, errMsg)
		if frame != lastRender {
			_, _ = os.Stdout.WriteString(frame)
			lastRender = frame
		}
	}

	syncCursorToCurrent := func(cur string) {
		for i, d := range list {
			if d.Name == cur {
				cursor = i
				break
			}
		}
	}

	t.setOption("@russh_list", encodeDevices(list))
	startRefresh()

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		draw()

		select {
		case res := <-refreshCh:
			loading = false
			if res.err != nil {
				errMsg = res.err.Error()
				// Keep previous reachable entries rather than wiping the sidebar.
				if len(list) == 0 {
					list = []Device{here}
				}
			} else {
				errMsg = ""
				list = buildSidebarDevices(res.devices, selfHost)
			}
			t.setOption("@russh_list", encodeDevices(list))
			t.setOption("@russh_error", errMsg)
			if cur := t.option("@russh_current"); cur != "" {
				syncCursorToCurrent(cur)
			}
			lastRefresh = time.Now()
			lastRender = ""
		case k, ok := <-keys:
			if !ok {
				return 0
			}
			_, _, height := t.sidebarState(sidebarPaneID)
			visible := visibleDeviceRows(height, footerLineCount(errMsg != "", len(list) > height-headerRows-3))
			switch k.kind {
			case keyUp:
				if cursor > 0 {
					cursor--
					scroll = ensureVisible(cursor, scroll, len(list), visible)
					t.setOption("@russh_scroll", strconv.Itoa(scroll))
				}
			case keyDown:
				if cursor+1 < len(list) {
					cursor++
					scroll = ensureVisible(cursor, scroll, len(list), visible)
					t.setOption("@russh_scroll", strconv.Itoa(scroll))
				}
			case keyPgUp:
				cursor -= visible
				if cursor < 0 {
					cursor = 0
				}
				scroll = ensureVisible(cursor, scroll, len(list), visible)
				t.setOption("@russh_scroll", strconv.Itoa(scroll))
			case keyPgDn:
				cursor += visible
				if cursor >= len(list) {
					cursor = len(list) - 1
				}
				scroll = ensureVisible(cursor, scroll, len(list), visible)
				t.setOption("@russh_scroll", strconv.Itoa(scroll))
			case keyHome:
				cursor = 0
				scroll = ensureVisible(cursor, scroll, len(list), visible)
				t.setOption("@russh_scroll", strconv.Itoa(scroll))
			case keyEnd:
				if len(list) > 0 {
					cursor = len(list) - 1
					scroll = ensureVisible(cursor, scroll, len(list), visible)
					t.setOption("@russh_scroll", strconv.Itoa(scroll))
				}
			case keyRight, keyEsc:
				t.focusView()
			case keyCtrlC:
				if t.option("@russh_current") == "" {
					t.quit()
					return 0
				}
				_, _ = t.run("detach-client", "-s", exactSession())
			case keyEnter:
				if cursor >= 0 && cursor < len(list) {
					t.selectDevice(exe, list[cursor].Name)
				}
			case keyChar:
				switch k.ch {
				case 'q':
					t.quit()
					return 0
				case 'r':
					startRefresh()
				case 'k':
					if cursor > 0 {
						cursor--
						scroll = ensureVisible(cursor, scroll, len(list), visible)
						t.setOption("@russh_scroll", strconv.Itoa(scroll))
					}
				case 'j':
					if cursor+1 < len(list) {
						cursor++
						scroll = ensureVisible(cursor, scroll, len(list), visible)
						t.setOption("@russh_scroll", strconv.Itoa(scroll))
					}
				case 'd':
					target := t.option("@russh_current")
					if !plain(target) || isLocalDevice(target, selfHost) {
						if cursor >= 0 && cursor < len(list) && !isLocalDevice(list[cursor].Name, selfHost) {
							target = list[cursor].Name
						}
					}
					if len(s.Desktop) > 0 && plain(target) && !isLocalDevice(target, selfHost) {
						t.openDesktop(exe, target)
					} else if len(s.Desktop) == 0 {
						errMsg = "desktop not set"
					}
				default:
					if k.ch >= '1' && k.ch <= '9' {
						idx := int(k.ch - '1')
						if idx < len(list) {
							cursor = idx
							scroll = ensureVisible(cursor, scroll, len(list), visible)
							t.setOption("@russh_scroll", strconv.Itoa(scroll))
							t.selectDevice(exe, list[idx].Name)
						}
					}
				}
			}
		case <-wake:
			if cur := t.option("@russh_current"); cur != "" {
				syncCursorToCurrent(cur)
			}
		case <-ticker.C:
			if !loading && !lastRefresh.IsZero() && time.Since(lastRefresh) >= refreshInterval {
				startRefresh()
			}
		}
	}
}

func runWelcome() int {
	setRawTTY()
	_, _ = os.Stdout.WriteString("\x1b[?25l")
	defer func() {
		_, _ = os.Stdout.WriteString("\x1b[?25h")
		restoreTTY()
	}()
	fmt.Print("\r\n  Russht Viewer\r\n\r\n" +
		"  Pick a device on the left (↑/↓ + Enter, 1-9, or click).\r\n" +
		"  Each device keeps its own live shell in the background.\r\n\r\n" +
		"  Controls:\r\n" +
		"    ↑/↓ or j/k + Enter  open or switch device\r\n" +
		"    Ctrl-]              jump between sidebar and shell\r\n" +
		"    d                   open desktop (when configured)\r\n" +
		"    r                   refresh device list\r\n" +
		"    Ctrl-C              detach (keep shells) or quit\r\n" +
		"    q                   quit viewer (from sidebar)\r\n")
	// Never echo raw escape sequences or exit with "Pane is dead" if the
	// welcome pane is ever focused; immediately hand focus back to the sidebar.
	t := defaultTmux()
	buf := make([]byte, 32)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil || n == 0 {
			return 0
		}
		t.focusSidebar()
	}
}

// buildSSHConnectCommand returns a connect command for device, adding a
// bounded ConnectTimeout for plain ssh commands that do not already specify one
// so offline hosts fail quickly instead of hanging on a blank pane for ~75s.
func buildSSHConnectCommand(words []string, device string) *exec.Cmd {
	if len(words) == 0 {
		return exec.Command(resolveProgram("ssh"), "-t", "-o", "ConnectTimeout=10", device)
	}
	if filepath.Base(words[0]) == "ssh" {
		hasTimeout := false
		for _, w := range words[1:] {
			if strings.Contains(strings.ToLower(w), "connecttimeout") {
				hasTimeout = true
				break
			}
		}
		if !hasTimeout {
			patched := make([]string, 0, len(words)+2)
			patched = append(patched, words[0])
			patched = append(patched, words[1:]...)
			patched = append(patched, "-o", "ConnectTimeout=10")
			return buildCommand(patched, device)
		}
	}
	return buildCommand(words, device)
}

func connectDevice(device string, inViewer bool) int {
	if !plain(device) {
		fmt.Fprintf(os.Stderr, "not a device name: %s\n", device)
		return 2
	}
	// Trap SIGINT in the viewer wrapper (NOT signal.Ignore, which children inherit
	// across exec!) so Ctrl-C during a hanging SSH handshake interrupts only the
	// child command and never kills __connect with tmux "Pane is dead".
	if inViewer {
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt)
		defer signal.Stop(sigCh)
	}
	s := loadSettings()
	selfHost := localHostName()
	local := isLocalDevice(device, selfHost)
	for {
		var cmd *exec.Cmd
		if local {
			shell := os.Getenv("SHELL")
			if shell == "" {
				shell = "/bin/sh"
			}
			cmd = exec.Command(shell, "-l")
		} else {
			if inViewer {
				fmt.Fprintf(os.Stderr, "\x1b[2mconnecting to %s...\x1b[0m\r\n", device)
			}
			cmd = buildSSHConnectCommand(s.Connect, device)
		}
		cmd.Env = stripTmuxEnv(os.Environ())
		cmd.Stdin = os.Stdin
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr

		code := 0
		if err := cmd.Run(); err != nil {
			if exitErr, ok := err.(*exec.ExitError); ok {
				code = exitErr.ExitCode()
			} else {
				code = 127
			}
		}
		if !inViewer {
			return code
		}
		if shouldCloseOnExit(local, code) {
			defaultTmux().closeViewPane(os.Getenv("TMUX_PANE"))
			return code
		}
		suffix := ""
		if code != 0 {
			suffix = " with an error"
		}
		fmt.Printf("\r\n[%s: disconnected%s]\r\nEnter reconnect · q quit · Ctrl-] sidebar\r\n", device, suffix)
		setRawTTY()
		var buf [1]byte
		reconnect := false
		for {
			n, err := os.Stdin.Read(buf[:])
			if err != nil || n == 0 {
				restoreTTY()
				return code
			}
			if buf[0] == '\r' || buf[0] == '\n' {
				reconnect = true
				break
			}
			if buf[0] == 'q' || buf[0] == 'Q' {
				restoreTTY()
				defaultTmux().quit()
				return code
			}
			if buf[0] == 0x03 || buf[0] == 0x1b {
				defaultTmux().focusSidebar()
			}
		}
		restoreTTY()
		if !reconnect {
			return code
		}
	}
}

func runDesktop(device string) int {
	if !plain(device) || isLocalDevice(device, localHostName()) {
		fmt.Fprintf(os.Stderr, "not a device name: %s\n", device)
		return 2
	}
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt)
	defer signal.Stop(sigCh)
	s := loadSettings()
	cmd := buildCommand(s.Desktop, device)
	if cmd == nil {
		fmt.Fprintln(os.Stderr, "desktop command is not configured")
		return 1
	}
	cmd.Env = stripTmuxEnv(os.Environ())
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	code := 0
	if err := cmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			code = 127
		}
	}
	fmt.Printf("\r\n[%s desktop: closed]\r\nq quit · Ctrl-] or click left for sidebar\r\n", device)
	setRawTTY()
	defer restoreTTY()
	buf := make([]byte, 32)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil || n == 0 {
			return code
		}
		if n == 1 && (buf[0] == 'q' || buf[0] == 'Q') {
			restoreTTY()
			defaultTmux().quit()
			return code
		}
		defaultTmux().focusSidebar()
	}
}
