package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	version       = "0.5.1"
	sessionName   = "russh"
	defaultSocket = "russhtviewer"
	socketEnvVar  = "RUSSH_TMUX_SOCKET"
	sidebarWidth  = 24
	headerRows    = 2
)

// Settings holds read-only user configuration loaded from
// $XDG_CONFIG_HOME/russhtviewer/config or ~/.config/russhtviewer/config.
// Each key maps to a command split on whitespace.
type Settings struct {
	Devices []string
	Connect []string
	Desktop []string
}

func configPath() string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" && filepath.IsAbs(dir) {
		return filepath.Join(dir, "russhtviewer", "config")
	}
	home := os.Getenv("HOME")
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "russhtviewer", "config")
}

func parseSettings(text string) Settings {
	var s Settings
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		words := strings.Fields(val)
		switch strings.TrimSpace(key) {
		case "devices":
			s.Devices = words
		case "connect":
			s.Connect = words
		case "desktop":
			s.Desktop = words
		}
	}
	return s
}

func loadSettings() Settings {
	path := configPath()
	if path == "" {
		return Settings{}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Settings{}
	}
	return parseSettings(string(data))
}

// resolveProgram returns name if it contains a path separator or exists on
// PATH; otherwise it falls back to ~/.local/bin and standard Homebrew/local
// binary directories when present.
func resolveProgram(name string) string {
	if strings.ContainsRune(name, '/') {
		return name
	}
	if _, err := exec.LookPath(name); err == nil {
		return name
	}
	var dirs []string
	if home := os.Getenv("HOME"); home != "" {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"))
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin")
	for _, dir := range dirs {
		cand := filepath.Join(dir, name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	return name
}

// buildCommand turns settings words into an exec.Cmd, appending device if non-empty.
func buildCommand(words []string, device string) *exec.Cmd {
	if len(words) == 0 {
		return nil
	}
	args := make([]string, 0, len(words))
	args = append(args, words[1:]...)
	if device != "" {
		args = append(args, device)
	}
	return exec.Command(resolveProgram(words[0]), args...)
}

// plain reports whether name is safe to pass as a device argument and cannot
// be parsed as a command-line flag.
func plain(name string) bool {
	if len(name) == 0 || len(name) > 64 || name[0] == '-' {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		isAlpha := (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
		isDigit := b >= '0' && b <= '9'
		isSym := b == '-' || b == '_' || b == '.' || b == '@'
		if !isAlpha && !isDigit && !isSym {
			return false
		}
	}
	return true
}

// stripTmuxEnv returns a copy of env without TMUX or TMUX_PANE so nested
// terminal multiplexers started inside a view pane never hijack the viewer.
func stripTmuxEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		if strings.HasPrefix(entry, "TMUX=") || strings.HasPrefix(entry, "TMUX_PANE=") {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// shellQuote single-quotes text for POSIX shells (used by tmux run-shell).
func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}
