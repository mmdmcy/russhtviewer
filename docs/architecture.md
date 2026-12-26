# Architecture

One zero-dependency Go binary (standard library only), three parts:

- **The viewer** (`russhtviewer`): a tmux session `russh` with a fixed-width
  sidebar pane on the left and a view slot on the right. Server `escape-time`
  is set to `10` ms, `history-limit` to at least `10000`, `prefix` and
  `prefix2` to `None`, `status` to `off`, `mouse` to `on`, and `mode-keys` to
  `emacs` on the session so `Esc` exits copy-mode without altering global key
  tables. The `russh` key table forwards every keyboard key (including
  `Ctrl-b`) to the active pane and binds mouse clicks, double/triple clicks,
  drag-select, and wheel scrolling separately for the sidebar and view panes.
- **The sidebar** (`__sidebar`): lists `here` plus discovered devices,
  refreshes every minute (or on `r`), stores the encoded list, scroll offset,
  and any discovery error in tmux session options, and supports mouse click,
  wheel scrolling, `1`-`9`, `Up`/`Down`/`j`/`k` + `Enter`, `PgUp`/`PgDn`, `d`,
  `r`, and `q` (or clicking `q quit` in the footer).
- **Persistent view panes** (`__connect DEVICE`, `__desktop DEVICE`): each
  opened device runs in its own detached hidden tmux window tagged with
  `@russh_role=view`, `@russh_dev=<device>`, and `remain-on-exit on`.
  Switching devices uses `tmux swap-pane -d` instead of respawning, so every
  shell stays alive in the background. When a shell exits cleanly, its pane
  closes and another live view pane swaps in — or the viewer session closes
  cleanly when it was the last open pane. On a non-zero disconnect, `Enter`
  reconnects, `q` quits the viewer, and `Ctrl-]` focuses the sidebar. `TMUX`
  and `TMUX_PANE` are stripped from child environments so nested multiplexers
  never hijack the viewer.

State lives in tmux session and pane options (`@russh_view`, `@russh_sidebar`,
`@russh_sidebar_pid`, `@russh_list`, `@russh_current`, `@russh_scroll`,
`@russh_error`, `@russh_role`, `@russh_dev`); nothing is written to disk. The
settings (`~/.config/russhtviewer/config` or `$XDG_CONFIG_HOME/russhtviewer/config`)
are read, never written: `devices`, `connect`, and `desktop`, each a command
split on whitespace. Device names are validated (`[A-Za-z0-9._@-]`, never
starting with `-`, max 64 bytes) before they reach any command line.
