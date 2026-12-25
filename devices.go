package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Device represents a connectable host in the sidebar and CLI output.
type Device struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type rawDevice struct {
	Name    string          `json:"name"`
	ID      string          `json:"id"`
	State   string          `json:"state"`
	Offline json.RawMessage `json:"offline"`
}

func parseOffline(raw json.RawMessage) (isOffline bool, defined bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false, false
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err == nil {
		return strings.TrimSpace(s) != "", true
	}
	var b bool
	if err := json.Unmarshal(trimmed, &b); err == nil {
		return b, true
	}
	return false, false
}

func convertRawDevices(items []rawDevice, fromMachines bool) []Device {
	out := make([]Device, 0, len(items))
	for _, item := range items {
		name := ""
		switch {
		case plain(item.Name):
			name = item.Name
		case plain(item.ID):
			name = item.ID
		default:
			continue
		}
		state := "unknown"
		switch {
		case item.State != "":
			if item.State == "online" {
				state = "online"
			} else {
				state = "offline"
			}
		case len(item.Offline) > 0:
			offline, defined := parseOffline(item.Offline)
			if defined {
				if offline {
					state = "offline"
				} else {
					state = "online"
				}
			} else if fromMachines {
				state = "online"
			}
		case fromMachines:
			state = "online"
		}
		out = append(out, Device{Name: name, State: state})
	}
	return out
}

// parseDevices parses device JSON in any of the three supported shapes:
//  1. {"machines": [...]} (preferred when present and non-empty; carries "offline")
//  2. {"devices": [...]}
//  3. top-level array [...]
func parseDevices(data []byte) ([]Device, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("devices command returned empty output")
	}
	if trimmed[0] == '[' {
		var items []rawDevice
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("invalid devices JSON: %w", err)
		}
		return convertRawDevices(items, false), nil
	}
	if trimmed[0] != '{' {
		return nil, errors.New("invalid devices JSON: expected object or array")
	}
	var envelope struct {
		Machines []rawDevice `json:"machines"`
		Devices  []rawDevice `json:"devices"`
	}
	if err := json.Unmarshal(trimmed, &envelope); err != nil {
		return nil, fmt.Errorf("invalid devices JSON: %w", err)
	}
	if len(envelope.Machines) > 0 {
		return convertRawDevices(envelope.Machines, true), nil
	}
	if envelope.Devices != nil {
		return convertRawDevices(envelope.Devices, false), nil
	}
	if envelope.Machines != nil {
		return []Device{}, nil
	}
	return nil, errors.New("devices JSON has no machines or devices list")
}

// parseSSHConfig extracts plain Host entries from ~/.ssh/config, skipping
// wildcard patterns and hosts configured with User git.
func parseSSHConfig(text string) []Device {
	var devices []Device
	seen := make(map[string]struct{})
	var block []string
	isGit := false

	flush := func() {
		if !isGit {
			for _, name := range block {
				if _, ok := seen[name]; !ok {
					seen[name] = struct{}{}
					devices = append(devices, Device{Name: name, State: "unknown"})
				}
			}
		}
		block = block[:0]
		isGit = false
	}

	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		key := strings.ToLower(fields[0])
		if key == "host" || key == "match" {
			flush()
			if key == "host" {
				for _, host := range fields[1:] {
					if plain(host) {
						block = append(block, host)
					}
				}
			}
		} else if key == "user" && len(fields) >= 2 && fields[1] == "git" {
			isGit = true
		}
	}
	flush()
	return devices
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	return s
}

func loadDevices(s Settings) ([]Device, error) {
	if len(s.Devices) > 0 {
		cmd := buildCommand(s.Devices, "")
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			detail := firstLine(stderr.String())
			if detail != "" {
				return nil, fmt.Errorf("devices command failed: %s", detail)
			}
			return nil, fmt.Errorf("devices command failed: %w", err)
		}
		return parseDevices(stdout.Bytes())
	}

	home := os.Getenv("HOME")
	if home == "" {
		return []Device{}, nil
	}
	path := filepath.Join(home, ".ssh", "config")
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []Device{}, nil
		}
		return nil, fmt.Errorf("cannot read %s: %w", path, err)
	}
	return parseSSHConfig(string(data)), nil
}

// localHostName returns this machine's short lowercase hostname (e.g. "host"
// from "host.local"), or "" if unavailable.
func localHostName() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	h = strings.TrimSpace(h)
	if short, _, ok := strings.Cut(h, "."); ok {
		h = short
	}
	return strings.ToLower(strings.TrimSpace(h))
}

// isLocalDevice reports whether name refers to the local machine ("here" or
// this machine's own short hostname).
func isLocalDevice(name, selfHost string) bool {
	if name == "here" {
		return true
	}
	return selfHost != "" && strings.EqualFold(name, selfHost)
}

// buildSidebarDevices constructs the sidebar device list without duplicating
// the local machine: if found already contains selfHost, that device sits first
// as online and no synthetic "here" entry is added; otherwise "here" sits first.
// Remaining devices are ordered online-first.
func buildSidebarDevices(found []Device, selfHost string) []Device {
	var selfDev *Device
	rest := make([]Device, 0, len(found))
	for _, d := range found {
		if selfDev == nil && selfHost != "" && strings.EqualFold(d.Name, selfHost) {
			copyDev := Device{Name: d.Name, State: "online"}
			selfDev = &copyDev
			continue
		}
		if d.Name == "here" {
			continue
		}
		rest = append(rest, d)
	}
	ordered := sortDevicesOnlineFirst(rest)
	out := make([]Device, 0, len(ordered)+1)
	if selfDev != nil {
		out = append(out, *selfDev)
	} else {
		out = append(out, Device{Name: "here", State: "online"})
	}
	out = append(out, ordered...)
	return out
}

// sortDevicesOnlineFirst orders online devices before unknown and offline
// devices while preserving each group's original order.
func sortDevicesOnlineFirst(list []Device) []Device {
	rank := func(state string) int {
		switch state {
		case "online":
			return 0
		case "offline":
			return 2
		default:
			return 1
		}
	}
	out := make([]Device, 0, len(list))
	for targetRank := 0; targetRank <= 2; targetRank++ {
		for _, d := range list {
			if rank(d.State) == targetRank {
				out = append(out, d)
			}
		}
	}
	return out
}

func encodeDevices(list []Device) string {
	parts := make([]string, 0, len(list))
	for _, d := range list {
		parts = append(parts, d.Name+":"+d.State)
	}
	return strings.Join(parts, ",")
}

func decodeDevices(text string) []Device {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	parts := strings.Split(text, ",")
	out := make([]Device, 0, len(parts))
	for _, entry := range parts {
		name, state, ok := strings.Cut(entry, ":")
		if !ok || !plain(name) {
			continue
		}
		out = append(out, Device{Name: name, State: state})
	}
	return out
}
