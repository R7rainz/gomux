# gomux

A terminal multiplexer and session manager for developers, written in Go.

gomux keeps your shells and commands running in a background server, so you can close the terminal and come back to them later. It is built around projects: a `.gomux.toml` in a repo describes its panes and commands, and `gomux open .` brings them up, or reattaches if they're already running. It aims to work well with zero configuration and to stay small.

It is not a tmux replacement. tmux is everywhere and the right tool on remote servers; gomux targets the developer's own machine.

A pane behaves like your own terminal: it runs your shell, as you, with your environment and in your directory. Nothing is sandboxed.

## Status

**Pre-alpha: a single pane works, and nothing is released yet.** Progress is in [CLAUDE.md](CLAUDE.md#2-current-state) and the plan in its [roadmap](CLAUDE.md#9-roadmap).

What works today:
- `gomux new [name] [-c dir]` starts the server if none is running, and turns your terminal into a session running your shell.
  - Type, paste and resize as usual. nvim, btop, lazygit and fish run inside.
  - When the shell exits, gomux prints `[exited]` and gives your terminal back as it was.
- `gomux ls` lists sessions, and `gomux kill-server` stops the server and every session.

Not yet:
- **`attach` and `detach`,** coming next. A session keeps running when you close its terminal, but there is no way back to it yet; `gomux kill-server` ends it.
- **Everything else on the roadmap:** windows and splits, scrollback, the mouse, config files and project workspaces.

Try it from a clone:

```sh
go install ./cmd/gomux
gomux new
```

Good to know:
- **Stopping the server** (`gomux kill-server`, or its last session ending) hangs up every program in its panes, as closing a terminal window does. Programs started with `nohup` or `setsid` survive.
- **On macOS 27,** quitting your terminal app with Cmd-Q may stop the gomux server and its sessions, as it does tmux's. If it does, allow your terminal app under System Settings → General → Login Items & Extensions → Background app activity.

## Install (planned)

Once v0.1 is released:

- Homebrew (macOS, Linux): `brew install R7rainz/tap/gomux`
- Arch Linux (AUR): `yay -S gomux-bin`
- Debian/Ubuntu, Fedora, Arch: `.deb`, `.rpm` and `.pkg.tar.zst` packages on the [releases page](https://github.com/R7rainz/gomux/releases)
- From source: `go install github.com/R7rainz/gomux/cmd/gomux@latest`

## License

[MIT](LICENSE)
