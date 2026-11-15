# Security

Russht Viewer adds no access of its own: it runs `ssh` (or the `connect`
command its settings name) with whatever keys and host-key checks you
already have. It listens on nothing and stores no secret.

- Device names from the `devices` command or `~/.ssh/config` are validated
  before use, so a name can never become an ssh option. The settings file
  is yours: it runs what it names, as you.
- Version 0.1 used a shared bearer token and agents with shells; if you ran
  it, stop those agents and rotate that token.

Report a vulnerability through a private security advisory on GitHub.
