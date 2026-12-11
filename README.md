# Russht Viewer

A tmux window with your devices in a sidebar and one device's shell beside it. Click a device to switch the shell; each device's session keeps running in the background.

It uses plain SSH. It runs no agent, stores no token and opens no port.


## Layout

- `src/main.rs`: The whole program: the viewer, the sidebar, the connection, the settings reader and the unit tests.
- `docs/architecture.md`: The three parts (viewer, sidebar, connection) and where the state lives.
- `SECURITY.md`: The security notes: the program adds no access of its own.
- `Cargo.toml`, `Cargo.lock`: The package. It has no dependencies.
- `.env.example`: Placeholder settings for a fleet service. Not read by the program.


## Status

| Check                                  | Linux | macOS | Windows |
|----------------------------------------|-------|-------|---------|
| `cargo test --locked` (5 tests)        | Y     | N     | N       |
| `cargo clippy --locked`, no warnings   | Y     | N     | N       |
| `cargo fmt --check`                    | N     | N     | N       |
| `russhtviewer` opened in tmux, by hand | N     | N     | N       |

N: not run there, or the check fails. `cargo fmt --check` reports differences in 18 places, so it fails on Linux. The unit tests cover the device list, the settings and the command lines; the sidebar and the tmux panes were not run.


## Settings

The settings file is `~/.config/russhtviewer/config`, or `$XDG_CONFIG_HOME/russhtviewer/config`. Each line sets one command, as `key = command words`. The file is read and never written.

```
devices = COMMAND   # prints the devices as JSON: objects with "name" (or "id") and an optional "state"
connect = COMMAND   # opens a shell on a device; the device's name follows the words
desktop = COMMAND   # opens a device's desktop; the name follows the words
```

A key left out falls back:

- `devices`: the `Host` entries in `~/.ssh/config`.
- `connect`: `ssh -t DEVICE`.
- `desktop`: no desktop key.

A device name may hold letters, digits and `-_.@`, and must not start with `-`. Other names are refused before they reach a command line.


## Use

```sh
russhtviewer                    # open the viewer; click a device
russhtviewer devices [--json]   # list the devices it knows
russhtviewer connect DEVICE     # one device's shell in this terminal, without the viewer
```

In the sidebar:

| Key | Does |
|-----|------|
| click, or `1`-`9` | Switches the right pane to that device. |
| `d` | Opens the current device's desktop, when `desktop` is set. |
| `r` | Checks reachability again. The sidebar also checks every minute. |
| `q` | Closes the viewer. |

Every other key goes to the shell on the right.


## Build

Rust 1.85 or newer. The program uses only the standard library.

```sh
cargo build --release
cargo test --locked
```

The binary is `target/release/russhtviewer`. Needs `tmux` at run time, and SSH access to the devices. Runs on Linux, macOS and WSL. There is no native Windows build.

Version 0.1 had its own agents, registry and shared token. That code is kept at the git tag `agent-era`. Version 0.2 replaced it with SSH.


## License

MIT or Apache-2.0, see `LICENSE-MIT` and `LICENSE-APACHE`.
