package main

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	refreshInterval = 60 * time.Second
	wheelStep       = 3
)

type keyKind int

const (
	keyNone keyKind = iota
	keyChar
	keyUp
	keyDown
	keyEnter
	keyPgUp
	keyPgDn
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
	b.WriteString("\r\n\x1b[2m 1-9/jk+↵ d desk\r\n r refresh q quit\x1b[0m")
	return b.String()
}

func (t *tmuxClient) clickAt(exe, yStr string) int {
	y, err := strconv.Atoi(strings.TrimSpace(yStr))
	if err != nil || y < 0 {
		return 2
	}
	list := decodeDevices(t.option("@russh_list"))
	scroll, _ := strconv.Atoi(t.option("@russh_scroll"))
	errMsg := t.option("@russh_error")
	height := t.sidebarHeight()
	visible := visibleDeviceRows(height, footerLineCount(errMsg != "", len(list) > height-headerRows-3))
	scroll = clampScroll(scroll, len(list), visible)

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

func readKeys(out chan<- uiKey) {
	raw := make(chan byte, 32)
	go func() {
		defer close(raw)
		buf := make([]byte, 1)
		for {
			n, err := os.Stdin.Read(buf)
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
		case '\r', '\n':
			out <- uiKey{kind: keyEnter}
		case 0x1b:
			b2, ok := nextByte(40 * time.Millisecond)
			if !ok {
				continue
			}
			if b2 == '[' || b2 == 'O' {
				b3, ok := nextByte(40 * time.Millisecond)
				if !ok {
					continue
				}
				switch b3 {
				case 'A':
					out <- uiKey{kind: keyUp}
				case 'B':
					out <- uiKey{kind: keyDown}
				case '5':
					_, _ = nextByte(40 * time.Millisecond)
					out <- uiKey{kind: keyPgUp}
				case '6':
					_, _ = nextByte(40 * time.Millisecond)
					out <- uiKey{kind: keyPgDn}
				}
			}
		default:
			out <- uiKey{kind: keyChar, ch: b}
		}
	}
	close(out)
}

func runSidebar() int {
	stty := exec.Command("stty", "-icanon", "-echo", "-isig")
	stty.Stdin = os.Stdin
	_ = stty.Run()
	_, _ = os.Stdout.WriteString("\x1b[?25l")
	defer func() {
		_, _ = os.Stdout.WriteString("\x1b[?25h")
		restore := exec.Command("stty", "sane")
		restore.Stdin = os.Stdin
		_ = restore.Run()
	}()

	t := defaultTmux()
	exe := thisProgram()
	t.setOption("@russh_sidebar_pid", strconv.Itoa(os.Getpid()))
	wake := subscribeWake()

	s := loadSettings()
	keys := make(chan uiKey, 32)
	go readKeys(keys)

	here := Device{Name: "here", State: "online"}
	list := []Device{here}
	errMsg := ""
	cursor := 0
	scroll := 0
	stale := true
	lastRender := ""
	lastRefresh := time.Time{}

	draw := func(loading bool) {
		current := t.option("@russh_current")
		height := t.sidebarHeight()
		if rawScroll, err := strconv.Atoi(t.option("@russh_scroll")); err == nil {
			scroll = rawScroll
		}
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

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		if stale {
			draw(true)
			found, err := loadDevices(s)
			if err != nil {
				errMsg = err.Error()
				// Keep previous reachable entries rather than wiping the sidebar.
				if len(list) == 0 {
					list = []Device{here}
				}
			} else {
				errMsg = ""
				list = make([]Device, 0, len(found)+1)
				list = append(list, here)
				list = append(list, found...)
			}
			t.setOption("@russh_list", encodeDevices(list))
			t.setOption("@russh_error", errMsg)
			if cur := t.option("@russh_current"); cur != "" {
				syncCursorToCurrent(cur)
			}
			stale = false
			lastRefresh = time.Now()
			lastRender = ""
		}

		draw(false)

		select {
		case k, ok := <-keys:
			if !ok {
				return 0
			}
			height := t.sidebarHeight()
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
			case keyEnter:
				if cursor >= 0 && cursor < len(list) {
					t.selectDevice(exe, list[cursor].Name)
				}
			case keyChar:
				switch k.ch {
				case 'q':
					_, _ = t.run("kill-session", "-t", exactSession())
					return 0
				case 'r':
					stale = true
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
					if !plain(target) || target == "here" {
						if cursor >= 0 && cursor < len(list) && list[cursor].Name != "here" {
							target = list[cursor].Name
						}
					}
					if len(s.Desktop) > 0 && plain(target) && target != "here" {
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
			if time.Since(lastRefresh) >= refreshInterval {
				stale = true
			}
		}
	}
}

func runWelcome() int {
	fmt.Println("\n  Russht Viewer\n\n  Click a device on the left to open a shell there.\n  Each device keeps its own live shell in the background.\n\n  In the sidebar: click or 1-9 pick, arrows/jk+Enter select,\n  d desktop (when configured), r refresh, q quit.")
	buf := make([]byte, 1)
	_, _ = os.Stdin.Read(buf)
	return 0
}

func connectDevice(device string, inViewer bool) int {
	if !plain(device) {
		fmt.Fprintf(os.Stderr, "not a device name: %s\n", device)
		return 2
	}
	s := loadSettings()
	for {
		var cmd *exec.Cmd
		if device == "here" {
			shell := os.Getenv("SHELL")
			if shell == "" {
				shell = "/bin/sh"
			}
			cmd = exec.Command(shell, "-l")
		} else if c := buildCommand(s.Connect, device); c != nil {
			cmd = c
		} else {
			cmd = exec.Command("ssh", "-t", device)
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
		suffix := ""
		if code != 0 {
			suffix = " with an error"
		}
		fmt.Printf("\n[%s: disconnected%s] press Enter to reconnect or click a device on the left\n", device, suffix)
		var buf [1]byte
		n, err := os.Stdin.Read(buf[:])
		if err != nil || n == 0 {
			return code
		}
		if buf[0] != '\r' && buf[0] != '\n' {
			return code
		}
	}
}

func runDesktop(device string) int {
	if !plain(device) || device == "here" {
		fmt.Fprintf(os.Stderr, "not a device name: %s\n", device)
		return 2
	}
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
	fmt.Printf("\n[%s desktop: closed] click a device on the left\n", device)
	var buf [1]byte
	_, _ = os.Stdin.Read(buf[:])
	return code
}
