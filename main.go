package main

import (
	"encoding/json"
	"fmt"
	"os"
)

const helpText = `Russht Viewer: click between shells on your own devices.

Usage:
  russhtviewer                   open the viewer (click a device on the left)
  russhtviewer devices [--json]  list the devices it knows
  russhtviewer connect DEVICE    a shell on one device here, without the viewer
  russhtviewer install-app       add a desktop shortcut (.app on macOS, .desktop on Linux)

Devices come from the Host entries in ~/.ssh/config and open with ssh -t,
unless ~/.config/russhtviewer/config names commands for them, one per line:
  devices = COMMAND   prints the devices as JSON (machines, devices, or array)
  connect = COMMAND   opens a shell on a device; its name follows
  desktop = COMMAND   opens a device's desktop (the d key); its name follows
A fleet tool can write these. Plain SSH only: no agent, token or open port.
Needs tmux.`

func listCommand(asJSON bool) int {
	list, err := loadDevices(loadSettings())
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if asJSON {
		data, err := json.Marshal(list)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Println(string(data))
		return 0
	}
	for _, d := range list {
		fmt.Printf("%-24s %s\n", d.Name, d.State)
	}
	return 0
}

func run(args []string) int {
	if len(args) > 0 && args[0] == "install-app" {
		return installAppCommand(args[1:])
	}
	switch len(args) {
	case 0:
		return openViewer()
	case 1:
		switch args[0] {
		case "devices":
			return listCommand(false)
		case "__sidebar":
			return runSidebar()
		case "__welcome":
			return runWelcome()
		case "--version", "-V":
			fmt.Printf("russhtviewer %s\n", version)
			return 0
		case "help", "--help", "-h":
			fmt.Println(helpText)
			return 0
		}
	case 2:
		switch args[0] {
		case "devices":
			if args[1] == "--json" {
				return listCommand(true)
			}
		case "connect":
			return connectDevice(args[1], false)
		case "__click":
			return defaultTmux().clickAt(thisProgram(), args[1], "")
		case "__wheel":
			return defaultTmux().wheelScroll(args[1])
		case "__connect":
			return connectDevice(args[1], true)
		case "__desktop":
			return runDesktop(args[1])
		}
	case 3:
		if args[0] == "__click" {
			return defaultTmux().clickAt(thisProgram(), args[1], args[2])
		}
	}
	fmt.Fprintln(os.Stderr, helpText)
	return 2
}

func main() {
	os.Exit(run(os.Args[1:]))
}
