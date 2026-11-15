# Russht Viewer

Click between shells on your own devices.

Russht Viewer opens a tmux window with your devices in a sidebar on the
left and the shell of the one you picked on the right. Click another device
and the right side switches to it. Sessions keep running on each device, so
switching back is instant.

```
┌ devices ─────────┬──────────────────────────────────────────┐
│ ● here           │ admin@server:~$                          │
│ ● server         │                                          │
│ ○ old-laptop     │                                          │
│ ● laptop-wsl     │                                          │
└──────────────────┴──────────────────────────────────────────┘
```

No agent, no token, no open port. It opens plain SSH to the `Host` entries
in `~/.ssh/config`, or runs the commands its settings name, so a fleet tool
that knows your devices (their names, reachability, keys and jumps) can
supply the list and the connection.

## Settings

Optional, in `~/.config/russhtviewer/config` (or under `$XDG_CONFIG_HOME`),
one command per line:

```
devices = COMMAND   # prints the devices as JSON: objects with a "name" (or "id")
                    # and an optional "state" ("online", anything else is offline)
connect = COMMAND   # opens a shell on a device; the device's name follows
desktop = COMMAND   # opens a device's desktop (the d key); the name follows
```

Each one left out falls back: devices from `~/.ssh/config`, `ssh -t DEVICE`,
and no desktop. A program not on the PATH is also looked for in
`~/.local/bin`.

## Use

```bash
russhtviewer                   # open the viewer; click a device
russhtviewer devices [--json]  # list the devices it knows
russhtviewer connect DEVICE    # one device's shell here, without the viewer
```

In the sidebar: click a device, or press 1-9; `d` opens the current
device's desktop (when the settings name a `desktop` command); `r` checks reachability
again (it also does so every minute); `q` closes the viewer. Every other
key goes to the shell on the right, so a tmux or Mobailmux on the remote
device keeps its own Ctrl-b.

## Requirements

tmux, and SSH access to your devices. Runs wherever tmux does: Linux,
macOS, and WSL on Windows (no Windows build needed; Windows Terminal shows
it fine).

## Build

```bash
cargo build --release   # one binary, no dependencies
```

Version 0.1 had its own agents, registry and shared bearer token; it is kept
at the git tag `agent-era`. 0.2 replaced all of that with SSH.

## License

MIT or Apache-2.0.
