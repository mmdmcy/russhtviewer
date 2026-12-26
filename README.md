# Russht Viewer

A tmux window with your devices in a sidebar and one device's shell beside it. Click a device to switch the shell; each device keeps its own live shell running in a hidden tmux window, so switching back is instant.

It uses plain SSH. It runs no agent, stores no token and opens no port.


## Layout

- `main.go`: CLI entry point (`devices`, `connect`, version and help) and internal subcommands.
- `config.go`: Read-only settings loader, program lookup, device name validation and `TMUX` env stripping.
- `devices.go`: JSON device parsing (`machines`, `devices`, or top-level array), `~/.ssh/config` fallback and error reporting.
- `tmux.go`: Viewer session setup, mouse/scroll/drag bindings and persistent `swap-pane` switching.
- `sidebar.go`: Scrollable sidebar UI, keyboard navigation, refresh loop and device/desktop runners.
- `install_app.go`, `icon.png`: Desktop shortcut installer (`install-app` creates a `.app` bundle on macOS or `.desktop` entry on Linux).
- `wake_unix.go`, `wake_other.go`: Instant sidebar wakeup (`SIGUSR1` on Unix, no-op stub on Windows).
- `main_test.go`: Unit tests and isolated tmux integration tests.
- `docs/architecture.md`: How the viewer, sidebar and persistent panes fit together.
- `SECURITY.md`: Security notes: the program adds no access of its own.
- `go.mod`: Go 1.24 module with zero external dependencies.


## Status

| Check                                          | Linux | macOS | Windows |
|------------------------------------------------|-------|-------|---------|
| `go vet ./...`                                 | Y     | Y*    | N       |
| `go test -race -v -count=1 ./...`              | Y     | N     | N       |
| Isolated tmux integration tests                | Y     | N     | N       |
| Cross-compile (`CGO_ENABLED=0`)                | Y     | Y     | Y       |

`*` Cross-vetted with `GOOS=darwin GOARCH=arm64 go vet ./...`. Needs `tmux` at run time (Linux, macOS, WSL).


## Settings

The settings file is `~/.config/russhtviewer/config`, or `$XDG_CONFIG_HOME/russhtviewer/config`. Each line sets one command, as `key = command words`. The file is read and never written.

```
devices = COMMAND   # prints devices as JSON (machines, devices, or top-level array)
connect = COMMAND   # opens a shell on a device; the device's name follows the words
desktop = COMMAND   # opens a device's desktop; the name follows the words
```

Supported JSON formats from `devices`:

- `{"machines": [{"id": "host", "offline": ""}]}` (preferred when non-empty; non-empty `offline` marks it offline)
- `{"devices": [{"id": "host", "state": "online"}]}`
- `[{"name": "host", "state": "online"}]`

If the `devices` command fails or returns invalid JSON, `russhtviewer devices` exits non-zero with the error on stderr, and the sidebar displays a warning line instead of going blank.

A key left out falls back:

- `devices`: the `Host` entries in `~/.ssh/config` (skipping wildcards and `User git` entries).
- `connect`: `ssh -t DEVICE`.
- `desktop`: no desktop key.

A device name may hold letters, digits and `-_.@`, must not start with `-`, and is at most 64 bytes. Other names are refused before they reach a command line.


## Use

```sh
russhtviewer                    # open the viewer; click a device
russhtviewer devices [--json]   # list the devices it knows
russhtviewer connect DEVICE     # one device's shell in this terminal, without the viewer
russhtviewer install-app        # create a desktop shortcut (.app on macOS, .desktop on Linux)
```

In the sidebar:

| Input | Does |
|-------|------|
| click, `1`-`9`, or `Up`/`Down`/`j`/`k` + `Enter` | Switches the right pane to that device (keeping other shells alive in the background). |
| `Ctrl-]` | Jumps between the sidebar and the active device shell from anywhere (no mouse needed). |
| `Right` or `Esc` | Returns focus from the sidebar to the currently open device shell. |
| mouse wheel, `PgUp`/`PgDn`, `Home`/`End` | Scrolls the sidebar list when there are more devices than rows. |
| `d` | Opens the current device's desktop in its own pane (when `desktop` is set). |
| `r` | Refreshes the device list. The sidebar also refreshes every minute. |
| `Ctrl-C` | Detaches cleanly (keeping open shells running), or quits if no shell is open yet. |
| `q` or click `q quit` | Closes the viewer session cleanly (from the sidebar, or `q` on a disconnected/desktop prompt). |

Typing `exit` in a shell closes that device's pane and switches to another live shell, or exits the viewer cleanly back to your terminal when it was the last open shell. When a connection drops or fails with an error, press `Enter` to reconnect, `q` to quit, or `Ctrl-]` for the sidebar.

Focus starts in the sidebar so arrows, `1`-`9`, `Enter`, `Ctrl-C`, and `q` work immediately. Russht Viewer runs on its own isolated tmux socket (`-L russhtviewer`), never touching your default tmux server. In the view pane, every keyboard key except `Ctrl-]` (including `Ctrl-b`) passes straight through to the shell so nested `tmux` sessions work normally. `TMUX` and `TMUX_PANE` are stripped from spawned view shells so nested multiplexers never hijack the viewer. Mouse wheel scrolls history (entering `copy-mode -e` automatically), drag selects and copies to the OS clipboard (`pbcopy` / `wl-copy` / `xclip` / `xsel`), and `Esc` or `C-c` exits copy-mode cleanly.


## Build

Go 1.24 or newer. Zero third-party dependencies.

```sh
CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o russhtviewer .
go test -race -v -count=1 ./...
```

Version 0.1 had its own agents, registry and shared token (git tag `agent-era`). Version 0.2 replaced it with plain SSH. Version 0.5 rewrote the single binary in zero-dependency Go with persistent per-device panes, full mouse scroll and drag-select, `TMUX` stripping, rich JSON device parsing, visible errors, and scrollable keyboard navigation.


## License

MIT or Apache-2.0, see `LICENSE-MIT` and `LICENSE-APACHE`.
