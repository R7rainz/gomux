# gomux

A terminal multiplexer and session manager for developers, written in Go.

gomux keeps your shells and commands running in a background server, so you can close the terminal and come back to them later. It is built around projects: a `.gomux.toml` in a repo describes its panes and commands, and `gomux open .` brings them up, or reattaches if they're already running. It aims to work well with zero configuration and to stay small.

It is not a tmux replacement. tmux is everywhere and the right tool on remote servers; gomux targets the developer's own machine.

A pane behaves like your own terminal: it runs your shell, as you, with your environment and in your directory. Nothing is sandboxed.

## Status

**Pre-alpha: sessions of one pane work, and you can leave them and come back. Nothing is released yet.** The design and the full plan are in [CLAUDE.md](CLAUDE.md), and each change has its brief in [docs/briefs](docs/briefs).

### Progress to v0.1.0

The first release is for daily use.

```
███████████░░░░░░░░░  53%   9 of 17 features
```

- [x] Server: starts on demand, private socket, versioned handshake, graceful shutdown
- [x] `gomux new`: a session running your shell, shown in your terminal
- [x] `gomux ls` and `gomux kill-server`
- [x] Sessions keep running when you close the terminal
- [x] `gomux attach` and detaching (`` ` `` then `d`)
- [x] `gomux kill` and `gomux rename`
- [x] Terminal emulation: 256 colors and truecolor, alternate screen, cursor, wide characters
- [x] Any shell: sh, dash, bash, zsh, fish and nushell, tested in CI
- [ ] Full-screen apps: vim, nvim, htop, lazygit and btop. nvim and btop pass automated checks; a check by hand in a real terminal is pending.
- [x] Your terminal comes back as it was when gomux exits or its server goes away
- [ ] Windows: create, close, switch, rename
- [ ] Panes: split, close, move between, resize, zoom
- [ ] Scrollback, with keyboard and mouse scrolling
- [ ] Mouse: click to focus, wheel to scroll, passed through to apps that use it
- [ ] Status bar with the session name and window list
- [ ] Prefix keybindings
- [ ] A TOML config file, validated

### Roadmap

| Phase | Progress | |
|---|---|---|
| 0. Repo hygiene | `██████████` 100% | done |
| Prototype spike | `██████████` 100% | done |
| 1. Foundation: protocol, socket, server | `██████████` 100% | done |
| 2. Terminal engine: PTY, emulator, first client | `██████████` 100% | done: 6 of 6 |
| 3. Sessions | `██████████` 100% | done: 10 of 10 |
| 4. Windows and panes, then **v0.1.0** | `░░░░░░░░░░` 0% | next, after the terminal-colors item |
| 5. Terminal reliability: scrollback, copy mode | `░░░░░░░░░░` 0% | |
| 6. Configuration and project workspaces | `░░░░░░░░░░` 0% | |
| 7. Built-in plugins: git, system monitor, docker, tasks | `░░░░░░░░░░` 0% | |
| 8. External plugins | `░░░░░░░░░░` 0% | |
| 9. Polish | `░░░░░░░░░░` 0% | |

These are updated as each work item lands. The details are in [CLAUDE.md §2](CLAUDE.md#2-current-state) and [§9](CLAUDE.md#9-roadmap).

### Try it

From a clone:

```sh
go install ./cmd/gomux
gomux                # the session "main", created if it's missing
gomux new api -c ~/code/api
gomux attach api     # or plain `gomux attach`: the session used last
gomux ls
gomux rename api web
gomux kill web
```

Type, paste and resize as usual. Press `` ` `` then `d` to detach: the session keeps running, and gomux gives your terminal back. Press `` ` `` twice to type a backtick. When the shell exits, gomux prints `[exited]`.

Good to know:
- **Closing the terminal doesn't end a session.** Its programs keep running, and `gomux attach` shows them again, screen intact. Attaching from a second terminal moves the session there.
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
