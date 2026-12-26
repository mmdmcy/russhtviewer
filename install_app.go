package main

import (
	_ "embed"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

//go:embed icon.png
var embeddedAppIconPNG []byte

// installAppOS can be overridden in tests to exercise macOS and Linux paths.
var installAppOS = runtime.GOOS

type installAppOptions struct {
	Name   string
	Dir    string
	DryRun bool
	Remove bool
	Bin    string
}

func validAppName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	if name[0] == '.' || name[0] == '-' || name[0] == ' ' {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == ' ' || c == '.' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

func appSlug(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'A' && c <= 'Z':
			b.WriteByte(c + ('a' - 'A'))
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('-')
		}
	}
	if b.Len() == 0 {
		return "russhtviewer"
	}
	return b.String()
}

func appExecName(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		}
	}
	if b.Len() == 0 {
		return "RusshtViewer"
	}
	return b.String()
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func defaultAppDir(goos string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if goos == "darwin" {
		if f, err := os.CreateTemp("/Applications", ".russhtviewer-write-check-*"); err == nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			return "/Applications", nil
		}
		return filepath.Join(home, "Applications"), nil
	}
	if xdg := os.Getenv("XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "applications"), nil
	}
	return filepath.Join(home, ".local", "share", "applications"), nil
}

func parseInstallAppArgs(args []string) (installAppOptions, bool, error) {
	opts := installAppOptions{Name: "Russht Viewer"}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "-h", "--help":
			return opts, true, nil
		case "--dry-run", "-n":
			opts.DryRun = true
		case "--remove":
			opts.Remove = true
		case "--name":
			if i+1 >= len(args) {
				return opts, false, fmt.Errorf("install-app: --name requires a value")
			}
			i++
			opts.Name = args[i]
		case "--dir":
			if i+1 >= len(args) {
				return opts, false, fmt.Errorf("install-app: --dir requires a value")
			}
			i++
			opts.Dir = args[i]
		default:
			return opts, false, fmt.Errorf("install-app: unexpected argument %q", args[i])
		}
	}
	if !validAppName(opts.Name) {
		return opts, false, fmt.Errorf("install-app: invalid app name %q", opts.Name)
	}
	return opts, false, nil
}

func installApp(opts installAppOptions) (string, error) {
	goos := installAppOS
	dir := opts.Dir
	if dir == "" {
		var err error
		dir, err = defaultAppDir(goos)
		if err != nil {
			return "", err
		}
	}
	slug := appSlug(opts.Name)
	bin := opts.Bin
	if bin == "" {
		bin = thisProgram()
	}

	if goos == "darwin" {
		app := filepath.Join(dir, opts.Name+".app")
		if opts.Remove {
			if opts.DryRun {
				return fmt.Sprintf("Would remove %s", app), nil
			}
			if _, err := os.Stat(app); os.IsNotExist(err) {
				return fmt.Sprintf("Not installed: %s", app), nil
			}
			if err := os.RemoveAll(app); err != nil {
				return "", err
			}
			return fmt.Sprintf("Removed %s", app), nil
		}
		if opts.DryRun {
			return fmt.Sprintf("Would install %s", app), nil
		}
		execName := appExecName(opts.Name)
		contents := filepath.Join(app, "Contents")
		macosDir := filepath.Join(contents, "MacOS")
		resDir := filepath.Join(contents, "Resources")
		if err := os.MkdirAll(macosDir, 0o755); err != nil {
			return "", err
		}
		if err := os.MkdirAll(resDir, 0o755); err != nil {
			return "", err
		}
		plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleName</key><string>%s</string>
  <key>CFBundleDisplayName</key><string>%s</string>
  <key>CFBundleIdentifier</key><string>com.russhtviewer.app.%s</string>
  <key>CFBundleExecutable</key><string>%s</string>
  <key>CFBundleIconFile</key><string>%s</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>%s</string>
  <key>LSUIElement</key><true/>
</dict>
</plist>
`, opts.Name, opts.Name, slug, execName, slug, version)
		if err := os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(plist), 0o644); err != nil {
			return "", err
		}
		launchCmdPath := filepath.Join(resDir, "launch.command")
		launchCmd := fmt.Sprintf("#!/bin/zsh -l\nexport PATH=\"/opt/homebrew/bin:/usr/local/bin:$HOME/.local/bin:$PATH\"\nexec %s\n", shellSingleQuote(bin))
		if err := os.WriteFile(launchCmdPath, []byte(launchCmd), 0o755); err != nil {
			return "", err
		}
		launcherPath := filepath.Join(macosDir, execName)
		launcher := fmt.Sprintf("#!/bin/sh\nexec open -a Terminal %s\n", shellSingleQuote(launchCmdPath))
		if err := os.WriteFile(launcherPath, []byte(launcher), 0o755); err != nil {
			return "", err
		}
		if len(embeddedAppIconPNG) > 0 {
			tmpPNG := filepath.Join(resDir, slug+".png")
			icns := filepath.Join(resDir, slug+".icns")
			if err := os.WriteFile(tmpPNG, embeddedAppIconPNG, 0o644); err == nil {
				if _, err := exec.LookPath("sips"); err == nil {
					_ = exec.Command("sips", "-s", "format", "icns", tmpPNG, "--out", icns).Run()
				}
				_ = os.Remove(tmpPNG)
			}
		}
		if _, err := exec.LookPath("codesign"); err == nil {
			_ = exec.Command("codesign", "-s", "-", "--force", app).Run()
		}
		_ = exec.Command("touch", app).Run()
		return fmt.Sprintf("Installed %s", app), nil
	}

	desktop := filepath.Join(dir, slug+".desktop")
	if opts.Remove {
		if opts.DryRun {
			return fmt.Sprintf("Would remove %s", desktop), nil
		}
		if _, err := os.Stat(desktop); os.IsNotExist(err) {
			return fmt.Sprintf("Not installed: %s", desktop), nil
		}
		if err := os.Remove(desktop); err != nil {
			return "", err
		}
		return fmt.Sprintf("Removed %s", desktop), nil
	}
	if opts.DryRun {
		return fmt.Sprintf("Would install %s", desktop), nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	entry := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=%s
Comment=Click between SSH shells on your devices
Exec=%s
Terminal=true
Categories=System;TerminalEmulator;
`, opts.Name, bin)
	if err := os.WriteFile(desktop, []byte(entry), 0o644); err != nil {
		return "", err
	}
	return fmt.Sprintf("Installed %s", desktop), nil
}

func installAppCommand(args []string) int {
	opts, showHelp, err := parseInstallAppArgs(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if showHelp {
		fmt.Println("Usage: russhtviewer install-app [--name NAME] [--dir DIR] [--dry-run] [--remove]")
		return 0
	}
	msg, err := installApp(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(msg)
	return 0
}
