# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

gomux is in the planning stage. This file is the project plan (scope, architecture, roadmap, packaging) and the source of truth for decisions. When a decision changes, update this file in the same change. Code and this file must never disagree silently. Per-feature detail lives in briefs under `docs/briefs/` (§12).

## 1. What we are building

gomux is a local-first terminal multiplexer and session manager for developers, written in Go. A long-lived **server** owns sessions → windows → panes; each pane is a PTY running a shell or a command. Thin **clients** attach and detach over a Unix socket. Closing the terminal never kills your work.

**Positioning.** gomux does not try to replace tmux. tmux is on every server, is the default over SSH, and has decades of configs and muscle memory behind it. gomux is for the developer's own machine:

- **Projects, not just sessions.** `gomux open .` brings up a project's panes and commands from a checked-in `.gomux.toml`, and reattaches if the project is already running.
- **Good with zero config.** Mouse, truecolor, clipboard, a short escape delay and visible keybinding hints all work out of the box.
- **Mouse and keyboard are equals** (the maintainer, 2026-12-03). Not everyone is fast on the keyboard, so moving between panes, splitting, resizing and switching all work with either.
- **One searchable command palette** for every action, including plugin actions.
- **Small, optional plugins for developers:** git, system monitor, docker, project tasks.

It works over SSH if installed on the remote host, but SSH use does not drive design decisions.

**A pane behaves like your bare terminal.**
- **Not a sandbox.** A pane runs your shell, as you, with your environment and working directory. Nothing is isolated.
- **Still a layer, like tmux.** The server owns each pane's PTY and emulator, and the client draws the screen. That is what lets work survive closing the terminal and lets panes split. The maintainer chose this over a pass-through design without splits on 2026-12-01.
- **Every difference from the bare terminal is a gap to close, not a feature.** Each brief names the gaps it touches. Known gaps:
  - **Terminal identity:** panes see `TERM=xterm-256color`, not your terminal's own, because the emulator implements only xterm's features (§6.6).
  - **Default colors:** apps that ask are told white on black. The terminal-colors item fixes this.
  - **Keys:**
    - Legacy encoding only, with no kitty keyboard protocol (§6.7).
    - Ctrl on non-Latin layouts and Alt+Shift+digit: the `gomux new` item.
    - Without the kitty protocol, ESC followed at once by a character of several code points (Alt+👍🏽, or Escape just before an emoji) loses both. Ultraviolet's decoder clears the text when it marks a key as Alt, so it's an upstream limit (item 013).
    - The backtick is the prefix (§6.7), so typing one takes two presses. Until the config file can change the prefix (Phase 6):
      - on layouts where it's a dead key (German, US-International), the prefix itself takes two strokes, `` ` `` then Space;
      - on non-Latin layouts (Russian, Greek), the prefix is typed on the Latin layout. gomux matches the character, not the key's US position, so a letter on that key, such as ё, stays a letter (brief 015).
  - **Scrollback and search:** gomux's own, in Phase 5.
  - **Mouse:** the windows-and-panes item.
  - **Images:** a non-goal (§5).

**The design must serve these workflows:**

1. `cd ~/code/api && gomux open .` → session `api` with the panes declared in `.gomux.toml`. Running it again attaches to the same session.
2. Close the terminal → processes keep running. `gomux attach api` brings them back with their screens intact.
3. Move between projects from the palette ("Switch session", "Open recent project").
4. Split, zoom, resize and navigate with the prefix key or the mouse.
5. Glance at the status bar: branch and dirty state, running containers, CPU/memory, windows with new activity or a finished command.

## 2. Current state

Phases 0 and 1 are done:
- **Item 001:** MIT `LICENSE`, `README.md`, CI, and `.goreleaser.yaml` (snapshot builds only, no publishers yet).
- **Item 002:** the prototype spike chose the emulator (`x/vt`), the UI library (Bubble Tea v2) and the input path (§6.7, §7). Its code was thrown away.
- **Item 003:** `internal/proto`, the wire protocol (§6.8).
- **Item 004:** the server on a private Unix socket (`internal/sock`, `internal/server`, `internal/client`, `internal/config` paths), plus the commands `gomux server`, `ls`, `kill-server` and `--version`.

Phase 2 has started:
- **Item 005** added a gofmt check to CI.
- **Item 006** added `internal/term`, which runs a program on a PTY with input, output, resize, exit and kill.
- **Item 007** organized the tests: shared helpers in `internal/testutil`, and the conventions in §15.
- **Item 008** added server-side screen state: `term.Pane` attaches an `x/vt` emulator to a `Term`, answers terminal queries, takes key and paste events, and returns screen snapshots (`proto.Screen`). The installed-shell test matrix runs in CI.
- **Item 009** added sessions to the server. `session.new` starts the client's login shell in a one-pane session and attaches the connection, which then receives the pane's screens and sends keys, pastes and resizes. The server stops when its last session ends, and `ls` shows each session's creation time and attachment.
- **Item 010** made screen snapshots about 8× cheaper, stopped panes from keeping scrollback nothing can show, and recorded that a pane must behave like the bare terminal (§1).
- **Item 011** upgraded `x/vt` to v0.1.1. 100 MB of scrolling output through a pane takes 3.5 s instead of 15.2 s, about what the program producing it needs, which closed the output-speed gap (§1).
- **Item 012** added `gomux new`. It starts the server if none is running, creates a session running your shell, and shows it in your terminal (a client in `internal/client`, on Bubble Tea until item 014) until the shell exits. It also brought:
  - a start-up lock against two servers racing;
  - startup errors written to the server's log;
  - held synchronized frames;
  - Ctrl on non-Latin layouts;
  - more outer-terminal variables removed from panes.
- **Item 013** fixed typing characters of several code points (👍🏽, flags, ❤️ from the emoji picker), which arrived as nothing.
- **Item 014** replaced Bubble Tea in the client with ultraviolet, the library under it (§6.7, §7):
  - no CPU while idle;
  - Escape in 10 ms instead of 50 on terminals without the kitty protocol;
  - half the CPU and a sixth of the garbage per frame.
  - Memory barely moved: 14 MB with btop at 200×50, from 15–16 MB, because ultraviolet keeps three full cell grids.

Phase 3 is done:
- **Item 015** added `gomux attach`, `detach`, `kill`, `rename` and plain `gomux`, and the prefix key, the backtick: `` ` `` then `d` detaches. Closing the terminal or detaching leaves a session running, and attaching shows it again, screen intact. Attaching takes a session over from the terminal showing it.

Next: the terminal-colors item (§6.6), then Phase 4. The maintainer chose features first on 2026-12-03, so the client renderer without cell grids (item 014's follow-up) is no longer planned. If quitting the terminal app kills the server on macOS 27 (§6.1), a launchd item comes first.

## 3. Commands

Commands that name packages which don't exist yet become useful as later phases land. Tool versions match the pins in `.github/workflows/ci.yml`; keep them in sync.

```sh
go run ./cmd/gomux new                          # a session in this terminal; starts the server if none is running
go build -o bin/gomux ./cmd/gomux               # plain `go build ./...` drops a ./gomux binary (git-ignored)
go test ./...
go test -race ./...                             # required before every change lands; the server is concurrent
go test ./internal/layout -run '^TestSplit$' -v # single test
go test ./internal/proto -run '^$' -fuzz FuzzRead -fuzztime 30s
GOMUX_REQUIRE_SHELLS='sh dash bash zsh fish' go test ./internal/term -run TestShells -v  # shell matrix; listed shells must be installed
gofmt -l .                                      # must print nothing; CI fails otherwise
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
go run golang.org/x/vuln/cmd/govulncheck@v1.9.0 ./...   # known-vulnerability scan of code + deps (§13)
go run github.com/goreleaser/goreleaser/v2@v2.20.2 release --snapshot --clean  # packaging dry run into dist/; first run compiles goreleaser (~4 min)
grep -H '^Status:' docs/briefs/*.md             # status of every work item (§12)
```

Keep a dev build away from an installed gomux: `GOMUX_SOCKET=/tmp/gomux-dev.sock bin/gomux ...`. Debug the server with `bin/gomux server --foreground --log-level debug` (logs go to stderr). Without `--foreground`, it logs to `~/.local/state/gomux/server.log`.

## 4. Working rules

- Work incrementally, one work item at a time, always in this order (§12): titled brief → user approval → implementation → tests (`go test -race ./...`) → security check (§13) → update this file if scope or architecture moved. No code before the user approves the brief.
- Never generate the whole app in one pass. No placeholder implementations, stubs for unsupported features, or "for later" interfaces and options.
- Don't silently change a decision recorded here. Propose it, then edit the relevant section.
- Use concrete types first. Add an interface only at a real seam (two or more implementations today, or a test that needs it). No DI frameworks or extra layers.
- Prefer the stdlib. Every new dependency must solve a meaningful problem and gets a row in §7 saying why.
- Behavior is config-driven. User-visible defaults live in `internal/config` from Phase 1 on, never as scattered constants.
- The core must be fully usable with zero plugins. A plugin may never block, crash or slow the core.
- Never log pane input/output, environment values or palette input.
- **Out of scope** unless this file changes: databases, HTTP/gRPC for local IPC, microservices, message brokers, Redis, Kubernetes, cloud accounts/auth, telemetry, AI features, a plugin marketplace or registry, and web or other complex frontends.

## 5. Scope

### CLI surface

```
gomux                     attach to "main" (general.default_session from Phase 6), creating it if missing (item 015)
gomux new [name] [-c dir] create a session and attach (item 012; --force skips the nesting guard)
gomux ls                  list sessions (name, created, attached; windows once they exist)
gomux attach [name]       attach, taking the session over from another terminal; no name: the one used last (item 015)
gomux detach              inside a pane: detach the terminal showing that pane's session (` then d is the usual way)
gomux kill <name>         kill a session; returns once its programs are gone
gomux rename <old> <new>
gomux help                print the usage
gomux open [dir]          create or attach the project session for dir (default .)    [Phase 6]
gomux reload              reload config                                               [Phase 6]
gomux config check        validate config without starting anything
gomux config default      print the default config
gomux kill-server         stop the server and every session
gomux server              hidden; runs the server (--foreground logs to stderr, --log-level)
gomux --version           binary version + protocol version, e.g. "gomux v0.1.0 (protocol 1)"
```

`gomux`, `attach` and `new` refuse to run inside a pane of the same server (`$GOMUX` names the socket they would use) unless `--force` is given, so nobody nests a session inside itself by accident. Plain `gomux` takes no flags; `gomux new --force` is the way past it. A pane of another server (another `GOMUX_SOCKET`) may run them; tmux checks the same thing through the terminal.

### Feature tiers

**v0.1: usable as a daily driver**
- Server autostart, Unix socket, versioned handshake, graceful shutdown with documented process semantics.
- Sessions: new, ls, attach, detach, kill, rename. They survive client disconnects.
- Windows: create, close, switch, rename. Panes: split horizontally and vertically, close, directional navigation, resize, zoom toggle.
- VT emulation through a library: 256 colors and truecolor, alternate screen, cursor, wide characters. bash, zsh, fish, vim, nvim, htop and lazygit work.
- Per-pane scrollback with keyboard and mouse scrolling.
- Mouse: click to focus, wheel to scroll. Mouse events are forwarded to apps that enable mouse mode.
- Status bar with the session name and window list.
- Prefix-based default keybindings; TOML config loading with validation.
- The user's terminal is always restored when the client exits or crashes.

**v0.x: the developer features (the reason to pick gomux)**
- Project workspaces: `.gomux.toml`, `gomux open`, a trust prompt, and a recent-projects list.
- Built-in layouts: `even-horizontal`, `even-vertical`, `main-vertical` (main + secondary), `tiled`.
- Command palette backed by a central command registry; a keybinding hint overlay (which-key style).
- A help screen inside gomux with every key, mouse action and config option (wanted by the maintainer on 2026-12-03, with the which-key popup; Phase 4's brief proposes when).
- Copy mode: select and search scrollback, copy to the system clipboard via OSC 52. OSC 52 from apps (an nvim yank) is passed through.
- Multiple clients on one session.
- Config reload, keybinding remapping, themes for gomux's own chrome.
- Built-in plugins: git, system monitor, docker, workspace tasks.
- Window indicators for activity, bell and "command finished".
- Shell completions for bash, zsh and fish, plus a man page.

**Later, only when there is a concrete need**
- External WASM plugins (Phase 8).
- `gomux save`: write the current layout back to `.gomux.toml`. Recreate the last layout after a server restart (layout, cwd and commands only).
- Floating/scratch panes, popups.
- Scripting commands for editor integrations (`gomux split -- cmd`, `gomux send-keys`).
- Synchronized input across panes.
- OSC 8 hyperlinks, kitty keyboard protocol, undercurl/colored underlines (nvim diagnostics). Check what the emulator library already supports first; some of this may come for free.

**Non-goals**
- Native Windows (no ConPTY). WSL counts as Linux.
- tmux config or keybinding compatibility; tmux control mode (iTerm2 `-CC`).
- Keeping processes alive across a server exit. Only layout and commands can be restored.
- Images in panes (sixel, kitty graphics).
- Networked or shared sessions.
- A scripting language or custom layout DSL.

## 6. Architecture

### 6.1 Processes and socket

- One binary. `gomux server` is the server; every other subcommand is a client.
- **Autostart** (`client.DialOrStart`, item 012):
  - **Which commands start a server:** only those that create a session (`gomux`, `new`, `open`). `ls`, `attach`, `detach`, `kill`, `rename` and `kill-server` print "no server running" instead.
  - **How:** when nothing answers on the socket, the client re-execs itself (`os.Executable()`, never a `PATH` lookup) as `gomux server`. It runs with `SysProcAttr{Setsid: true}`, in `/` so it keeps no directory busy, with stdio on `/dev/null` and the client's environment. Go cannot fork, so re-exec is the way to daemonize.
  - **Waiting:** the client dials every 10 ms for up to 5 s. A goroutine waits on the server process, so a server that exits at start-up is reported at once and reaped. The error points to `server.log`, where a background server writes why it didn't start.
  - **Stale sockets:** the server removes them itself (`sock.Listen`).
  - **The start-up lock.** A server between bind and listen refuses connections just as a stale socket does. Without a lock, two servers starting at once (a terminal restoring tabs) could end with one deleting the other's fresh socket and leaving it running unreachable.
    - So `sock.Listen` holds an exclusive `flock` on `<socket>.lock` (0600, `O_NOFOLLOW`, never removed) across the stale check, bind and listen. The losing server then finds the winner answering, logs that at info level and exits.
    - A server holds the lock only for a moment, so another server waits at most 10 s for it (`lockWait`). It also refuses a lock file owned by another user, which in a `GOMUX_SOCKET` directory others can write to could otherwise be held forever.
    - tmux takes the same lock, in the client.
  - **macOS 27.** Quitting a terminal app (Cmd-Q) can make launchd kill every process the app started, `setsid` daemons included. tmux is affected too (tmux#5465); herdr works around it with a one-shot `launchctl bootstrap gui/$UID` job (herdr#4920).
    - It seems to depend on the app being allowed under System Settings → General → Login Items & Extensions → Background app activity, which is the workaround until gomux needs its own.
    - Separately, after a GUI logout a surviving server loses DNS and user lookups (herdr#4100). The fix needs private Mach APIs, which `CGO_ENABLED=0` rules out. Known limit.
- **Socket path** (`config.SocketPath`, item 004):
  - `$GOMUX_SOCKET`, used as given, but made absolute from the current directory, so every client and the server (which runs in `/`) mean the same file (item 012);
  - else `$XDG_RUNTIME_DIR/gomux/default.sock`;
  - else `$TMPDIR/gomux-$UID/default.sock`. macOS has no `XDG_RUNTIME_DIR`, and `$TMPDIR` falls back to `/tmp`.
  - Relative XDG paths are ignored, as the XDG spec requires. A path longer than `sun_path` allows (103 usable bytes on macOS, 107 on Linux) is an error that suggests `GOMUX_SOCKET`.
- **Socket safety** (`internal/sock`):
  - **The directory.** gomux creates its own directory with mode 0700. An existing one must be a real directory (`Lstat`, so no symlinks), owned by us, with no group or other access; otherwise gomux **refuses** with the fix rather than repairing it. `$GOMUX_SOCKET`'s directory is the user's choice and isn't checked.
  - **The socket.** It is 0600.
  - **What's already at the path:**
    - a live server → "already running";
    - a socket that refuses connections → removed as stale;
    - anything that isn't a socket → refused.
  - **Peer check, both directions:** the server rejects clients from another UID, and the client refuses a server run by another UID. Both use kernel peer credentials: `SO_PEERCRED` on Linux, `LOCAL_PEERCRED` and `LOCAL_PEERPID` on macOS, via `golang.org/x/sys/unix`.
- The server is the source of truth for runtime state, outlives its clients, and exits when its last session ends, like tmux (item 009). A server that has no session yet, such as one just started, keeps running.
- **Upgrades:**
  - `brew upgrade` or `apt upgrade` does not restart a running server. It never talks across versions silently.
  - On a protocol-version mismatch, every command explains it and points to `gomux kill-server`.
  - `kill-server` can't use the protocol with such a server, so it sends SIGTERM to the server's PID instead (the server's graceful shutdown). The PID is reported by the kernel at connect time, after the same-UID check, and PIDs ≤ 1 are refused.

### 6.2 Packages

Create a package only when its phase needs it.

```
cmd/gomux/        main: subcommand dispatch with stdlib flag; no logic
internal/proto/   envelope, message types, length-prefixed framing, protocol version. Pure, no OS calls
internal/sock/    Unix socket transport: private-directory and stale-socket checks, listen, dial, peer credentials
internal/server/  listener, client connections, event loop, Session/Window/Pane model, command registry
internal/layout/  layout tree: split, close, resize, navigate, compute rects. Pure, no I/O
internal/term/    PTY, process spawn/lifecycle, VT emulator wrapper (one per pane)
internal/client/  terminal UI on ultraviolet: input, keybindings, composing panes and chrome, palette UI
internal/config/  defaults, XDG paths, TOML loading, validation, keybinding parsing
internal/plugin/  built-in plugin interface and manager; one subpackage per plugin
internal/testutil/ helpers shared by tests only; never imported by production code (§15)
```

Dependencies point one way: `client → proto, sock, config`; `server → proto, sock, layout, term, config, plugin`; `term → proto` (screen snapshots are wire types); `cmd/gomux` wires them together and resolves paths. `client` never imports `server` or `term`, and `layout` imports nothing internal. A cycle means the design is wrong. Don't paper over it with an interfaces package.

### 6.3 Concurrency

- **One event-loop goroutine** in the server owns every session, window, pane and layout. Client connections and panes talk to it over channels, and it never blocks on I/O or on a client. This replaces lock-per-struct designs.
  - Starting a pane's process (fork and exec, milliseconds) runs in the loop. `Kill`, which can take seconds, never does: it runs at shutdown and, for `session.kill`, on a goroutine of its own.
  - **Shutdown order** (`kill-server`, SIGTERM, SIGINT, or the last session ending): close the listener, which removes the socket; kill every pane in parallel, and wait for any `session.kill` still running; close every client's outbox. Each connection then gets 1 s to send what is left before it closes, so when `kill-server` returns, every pane is gone.
  - **Killing one session** (`session.kill`, item 015): the loop starts the pane's `Kill` on a goroutine the server owns (`kills`, waited for at shutdown) and goes on serving.
    - The caller's reply waits in the session (`killers`). It is sent once the session has ended (its pane is `Done`) and `Kill` has returned, whichever comes last. `Kill` waits for the pane's whole process group, which can outlive the main program by its 2 s grace, so `gomux kill` returns when the programs are gone.
    - A second kill of the same session waits for the same moment. Meanwhile nobody can attach to the session.
    - The server stops with its last session only once every kill has returned, so the replies go out first.
- **Each pane's `term.Term`** (item 006) owns three goroutines:
  - **reader:** continuously drains the PTY master into `Spec.Output` (the pane's emulator, guarded by its own mutex; each write signals the pane's `Changed()`). It must never stall: if nobody reads the PTY, the program in the pane blocks on write. It keeps draining even when `Output` fails, and it discards anything still read after `Done()`, so a torn-down pane never receives output.
  - **writer:** writes queued input to the master. `Term.Write` never blocks the caller.
    - While input is queued or in flight, a write that would push the total past 1 MiB fails, so a program that stops reading its input stalls only itself.
    - A write into an idle queue is accepted whatever its size (a large paste).
    - Once the PTY breaks, `Write` fails rather than queuing input that would never be delivered.
  - **waiter:** `cmd.Wait()` reaps the process, then it waits up to 200 ms for the last output, closes the master and closes `Done()`. `ExitState()` gives the exit code or signal.
- **Each pane's emulator** (`term.Pane`, item 008) is a plain `vt.Emulator` behind one mutex. Output from the reader, key and paste events, resize and snapshots all take it, so a snapshot is one consistent moment. `vt.SafeEmulator` was rejected: it locks per call (a 2,000-cell snapshot could catch a half-updated line) and its `Read` checks an unsynchronized flag.
  - **Synchronized frames** (item 012, as in tmux). While an app draws a frame inside `CSI ?2026h` … `CSI ?2026l`, its output doesn't signal `Changed` until the frame ends, so no client gets half of it.
    - The end of a frame always signals, even when the next frame starts in the same read.
    - Meanwhile `Snapshot` returns the screen as it was when the frame began, so a client attaching or a resize never gets half a frame either.
    - A frame left open signals after 1 s (`syncCap`).
  - **Telling apps the mode is supported.** `x/vt` reports mode 2026 as unknown until it has been set once, so a new pane sets it off at the start. Apps that ask first, such as nvim, then use it.
- **Each pane's emulator reply pipe** (`x/vt`): query replies and encoded input both come out of `emu.Read`, an `io.Pipe` that blocks the emulator until someone reads. One goroutine per pane (the reply drain) hands them to `Term.Write`. Two caveats found in the spike, both handled:
  - Replies are written while the emulator's lock is held. If the app stops reading its input and the PTY's input buffer fills, a drain that wrote to the PTY would block, and with it the pane's emulator writes and screen reads. `Term.Write` never blocks (its queue is capped at 1 MiB), and once the queue is full the drain drops the bytes, so a stuck app stalls only its own input. `TestStuckProgramDoesNotStallScreen` guards this.
  - In `x/vt` v0.1.0, `Close()` raced with a concurrent `Read` (an unsynchronized flag, found with the race detector), so gomux closed `emu.InputPipe()` directly instead. v0.1.1 made the flag atomic. When the `Term` is done, a goroutine now calls the emulator's `Close`, which ends the drain (item 011).
- **Each pane's forwarder** (server, item 009) waits on the pane's `Changed()` and `Done()` and passes both to the loop.
  - After passing a change it sleeps 1/60 s, and changes meanwhile collapse into the one waiting signal. That is the whole render tick: a pane costs at most about 60 screens a second, so `cat bigfile` can't flood the socket.
  - Typing echoes without delay, and an idle pane costs nothing: there is no ticker.
- **Each client** has a reader goroutine (decode frames → loop) and a writer goroutine that sends an ordered outbox (`internal/server/client.go`).
  - A screen is queued as a marker, at most one per client at a time, and the writer takes the snapshot when it reaches it. So a slow client skips screens instead of falling behind, its screens stay in order with replies and events, and snapshots cost the loop nothing.
  - The loop only queues without blocking. Besides its one screen, an outbox holds at most 64 messages; a client that lets it fill has stopped reading and is disconnected. A slow client never blocks the loop or a pane.
- Every goroutine has an owner and a `context` for shutdown. `go test -race` must pass.

### 6.4 Data model

```
Server   Sessions, Clients, PluginManager
Session  ID, Name, Windows (ordered), ActiveWindow, CreatedAt, AttachedClients,
         Workspace (root dir, source .gomux.toml, if any)
Window   ID, Name, Layout tree, ActivePane, Zoomed
Pane     ID, Term (a term.Pane: PTY + process + emulator), Cwd, Size, Title, ExitStatus
```

Until windows exist (Phase 4), a session holds its one pane directly; nothing refers to sessions by ID yet, so they have none. IDs are monotonically increasing integers per server, starting at 1. They are never reused and never slice indexes. Names are user labels, and session names are unique per server. A window's displayed number is its position, which is separate from its ID.

### 6.5 Layout tree (`internal/layout`)

- A node is either `Split{Dir, Children, Ratios}` or `Leaf{PaneID}`. Splits are n-ary: splitting a pane in the same direction as its parent adds a sibling instead of nesting.
- `Compute(tree, w, h) → map[PaneID]Rect` is pure and deterministic. Borders take one cell, rounding remainders go to the last child, and a minimum pane size is enforced. A split that would break the minimum is refused, not squeezed.
- Resizing shifts the ratio between a pane and its neighbor in the nearest ancestor split of that direction.
- Navigation picks the adjacent pane in the requested direction with the largest shared edge. Ties go to the most recently active pane.
- Named layouts are functions that rebuild the tree from the window's pane list. Zoom renders only the active pane and leaves the tree untouched.
- This package gets the most tests: table-driven cases plus property checks (rects tile the window exactly, nothing overlaps, every pane has a rect).

### 6.6 Terminal engine (`internal/term`)

- **Spawn** with `pty.StartWithSize` (creack/pty). The shell is `general.shell`, else `$SHELL`, else `/bin/sh`. `$SHELL` comes from the creating client's environment and is used only if it is an absolute path to an executable file; otherwise the pane gets `/bin/sh`, as in tmux (item 009; `general.shell` comes with config loading). It is started as a login shell (argv0 prefixed with `-`, e.g. `-fish`, like tmux) so the profile's PATH loads. This matters on macOS. Which shell it is never matters (§8).
- **Environment:** a new session inherits the environment of the client that created it, sent in the request. The server's own environment may be stale (PATH, virtualenvs). Panes also get `SHELL=<the shell the pane runs>` (as in tmux, so programs that start `$SHELL` never try one that was rejected), `TERM=xterm-256color`, `COLORTERM=truecolor`, `TERM_PROGRAM=gomux`, `GOMUX=<socket path>` and `GOMUX_PANE=<pane id>`.
  - **Variables identifying the outer terminal or multiplexer are removed** (`replacedVars` in `internal/server/session.go`). Otherwise shells and apps detect the outer terminal and use features our emulator doesn't implement:
    - `TERM_PROGRAM_VERSION`, `TERMINFO` and `GHOSTTY_*`;
    - since item 012, also iTerm2's, Terminal.app's (`TERM_SESSION_ID`), kitty's, WezTerm's, Alacritty's, VTE's (`VTE_VERSION`), Konsole's and Windows Terminal's, plus `TMUX`, `TMUX_PANE`, `STY` and zellij's own.
    - Add other terminals' variables as they're found.
  - `TERM` must advertise only what the emulator actually implements. Shipping our own terminfo entry is a non-goal.
- **Output:** PTY bytes go into the emulator (screen, alternate screen, cursor, modes, scrollback ring). Output is never treated as plain text.
  - **A pane keeps no scrollback until Phase 5 can show it** (`StartPane`, item 010).
    - `x/vt` gives each of its two screens 10,000 lines, about 250 MB in a 200-column pane. The alternate screen fills its own when vim or less scroll or clear.
    - `x/vt` has no API to turn that off: `SetScrollbackSize` ignores 0 and reaches only the main screen. So `StartPane` reaches both screens through reflection (`screens`).
    - If an `x/vt` upgrade moves them, `TestPaneKeepsNoScrollback` fails, and panes fall back to one line on the main screen.
- **Query replies:** the emulator's answers to device attributes, cursor-position reports and OSC 10/11 color queries are written back to the PTY. Without them, apps such as nvim and fish stall or misbehave (fish 4 shows no prompt until DA1 is answered).
  - Every reply `x/vt` can write is numeric or fixed. It has no title reports, clipboard reads or DCS replies, so pane output can't make it type chosen text back into the shell (item 008 checked the source; `TestPaneAnswersQueriesButNotHostileOnes` pins it).
  - **Known limits, both about default colors, to be solved together in the terminal-colors item, after the `gomux new` item:**
    - `x/vt` answers OSC 10/11 queries with white on black, so apps pick dark-background colors even in a light terminal. Fix: the client reports the outer terminal's colors and the server sets them as the emulator's defaults.
    - Default colors an app *sets* with OSC 10/11 (theme scripts such as base16-shell) aren't in snapshots: unstyled cells go out as the default (`""`). Fix: send the pane's default colors in `proto.Screen`.
- **Resize:** client SIGWINCH → `resize` message → server recomputes the layout → per pane, `pty.Setsize` (the kernel delivers SIGWINCH to the pane's foreground process group), then emulator resize. Both happen under the pane's lock, which the app's output also needs, so its redraw lands in an emulator that already has the new size; a resize the PTY refuses changes nothing (`Pane.Resize`). Until Phase 5, a session has one client: attaching takes it over (item 015), so the pane has that terminal's size. Phase 5 sets the policy for several clients (§11).
- **Paste** (`Pane.Paste`): bracketed if the app turned that on, with ESC and C1 controls removed from the text so it can't close the bracket early and run the rest as typed input. Line breaks are sent as CR, which is what Enter sends, as real terminals and tmux do. A paste goes to the `Term` in one `Write`, so it is accepted or refused whole (never cut, never missing its closing bracket), and an empty write through the reply pipe first keeps it in order with keys. That write goes to the pipe itself: `x/vt` v0.1.1's `SendText` skips empty writes, and a paste then overtook keys typed just before it (item 011; `TestPasteKeepsOrderWithKeys`).
- **Pane exit:** when the pane's *main* program exits, the pane closes, along with its window or session if it was the last one.
  - Its last output is drained for up to 200 ms. The pane doesn't wait for background jobs that still hold the PTY.
  - Those jobs get whatever the shell does on exit, the same as closing a terminal window (zsh and fish hang them up; bash only with `huponexit`).
  - Programs started with `nohup` or `setsid` keep running, as in tmux.
- **Killing a pane** (`Term.Kill`, item 006):
  - `kill(-pgid, SIGHUP)`, which is what closing a terminal window sends; interactive shells pass it on to their jobs.
  - Wait up to 2 s for the **whole group** to empty, then `kill(-pgid, SIGKILL)` whatever is left. That includes members that ignore SIGHUP and outlive the main program (a bug the item 006 code review caught).
  - Return once `Done()` closes. If nothing can be signalled (e.g. a `sudo` child), give up after a further 2 s, so server shutdown can't hang.
  - The program's PID is its process-group ID (`pty.StartWithSize` uses `setsid`). PIDs ≤ 1 are refused.
  - The group is signalled only while the pane is live or the group still has members. A group ID can't be reused while any member is alive.
  - **After `Done()`, `Kill` does nothing.** The pane has ended, jobs it left behind follow "Pane exit" above, and its group ID could by then belong to an unrelated group after PID wraparound (macOS PIDs only go up to 99999).
  - **Why not just close the master:** on macOS `creack/pty` opens it as a blocking descriptor, and Go postpones the real `close()` while the reader goroutine is blocked in `read()`. Item 006 measured it: closing the master alone didn't hang up `sleep` within 2 s.
- **Server shutdown** (`kill-server`, SIGTERM, SIGINT, or the last session ending): stop accepting connections and remove the socket, `Kill` every pane in parallel (SIGHUP, then SIGKILL after the grace period), give each connection up to 1 s to receive what is queued for it, and exit (§6.3). No process in a live pane's process group survives server shutdown; this must be stated in the README. Not covered: jobs left behind by panes whose program had already exited, programs started with `nohup` or `setsid`, and jobs an interactive shell moved to their own group that ignore the hang-up it forwards. If the server crashes, the kernel closes the PTY masters and the result is the same.
  - The server survives SIGHUP by catching and discarding it (`signal.Notify`), **not** `signal.Ignore`. An ignored signal stays ignored in every program the server starts, which would make panes deaf to `Kill`'s hang-up. Found by item 006's security review; `TestHangupsHandledNotIgnored` guards it.
- **Restoring the client terminal:** however the client ends, it undoes what it set (items 012 and 014):
  - It pops the kitty keyboard flags on the alternate screen that pushed them, and turns off modifyOtherKeys.
  - It leaves the alternate screen, which puts the cursor back where it was, and turns off bracketed paste.
  - It shows the cursor, back in the terminal's own style if a pane changed it, turns grapheme widths off if it turned them on, and restores cooked mode.
  - **How (`Attach` in `internal/client/ui.go`):**
    - If the terminal hasn't answered the start-up queries yet, it waits up to 1 s more (`awaitAnswer`). An answer arriving after the client would be typed into the user's shell.
    - `view.restore` writes all of it, then ultraviolet's `Terminal.Stop` restores cooked mode. If `Start` itself fails, `Stop` still runs, since `Start` can fail after making the terminal raw.
    - Ultraviolet's own reset is muted (`output`), because it would move the cursor to the bottom row and `[exited]` would print there.
    - It runs in a `defer`, so a panic restores the terminal too.
    - The goroutine reading events recovers its own panics and hands them to `Attach`, which raises them once the terminal is back.
  - **How it ends:**
    - Session end, a detach (`session.detached`) and server EOF arrive from that goroutine.
    - SIGTERM and SIGINT end the client the same way, printing `[terminated]`.
  - Only then are `[exited]`, `[detached (from session …)]`, `[server exited]` or `[terminated]` printed, as in tmux. Exited and detached exit with 0, the others with 1.
  - **A known upstream limit:** after `Stop`, ultraviolet's input goroutine stays in `read()` until one more byte arrives. The client exits right after, so it does no harm.
  - Unlike tmux, whose server owns the client's terminal, a server crash leaves the terminal restored.
  - `kill -9` on the client leaves it raw, as with any program.

### 6.7 Rendering and input

- **The server runs the emulators; clients never parse pane output.** A reattaching client needs the current screens, and several clients must see the same thing.
- **Server → client:** `pane.screen` events, each a whole `proto.Screen` (style runs and the cursor): one on attach, then one after each change, rate-limited (§6.3). Window state (pane rects, metadata) joins them with windows (Phase 4).
  - `shortcut: whole screens, not changed lines; scrolling output changes every line anyway. Item 009 measured a 200×50 screen with a truecolor change every 4 cells at 156 KB and 2.2 ms to snapshot and encode (537 KB and 3.2 ms with a change in every cell). If that shows up in profiles, add §6.8's binary frame.`
  - Item 010 cut the snapshot of such a screen from 1.7 ms to 0.21 ms, by converting a cell's style only when it differs from its neighbor's (`BenchmarkSnapshot`). Encoding it to JSON takes about 0.3 ms.
- **The client composes** pane contents at their rects, borders, the status bar, the palette and overlays, with ultraviolet (item 014). Whether gomux's own chrome uses Lipgloss is decided when the chrome arrives.
  - **Today:** one pane, full window, drawn cell by cell into ultraviolet's screen (`drawScreen`).
    - **What reaches the terminal:**
      - Ultraviolet writes only the changed cells, inside synchronized output where the terminal supports it (asked with DECRQM 2026; reset or permanently set both count).
      - Palette colors stay palette indexes, RGB stays RGB, and ultraviolet converts colors down for lesser terminals.
      - Control characters are removed from run text first (§13).
      - It uses no mouse, so the terminal's own selection keeps working.
    - **When it draws:** only when a screen arrives or the terminal is resized. Idle, it costs no CPU.
    - **Cost:** a 200×50 frame in which every cell changes takes 0.65 ms and leaves 155 KB of garbage (`BenchmarkDraw`). Bubble Tea's path took 1.24 ms and 941 KB on the same frames.
    - **Nothing is drawn until the terminal answers** its device-attributes query, or 1 s passes (`answerWait`).
      - That query goes out after ultraviolet's own mode-2027 query, and terminals answer in order.
      - Ultraviolet takes the 2027 answer on its own goroutine by writing to the screen, which isn't safe alongside the client's writes. Once the device attributes are back, that write is done.
      - If the 1 s passes first, the client fixes the width method (`SetWidthMethod`), which stops ultraviolet from taking a late 2027 answer at all.
    - **Memory:** `gomux new` sets GOGC=50 and GOMAXPROCS=2 once it starts drawing, which saved 1–2 MB.
      - Measured in tmux at 200×50: 9 MB idle, 14 MB with btop (Bubble Tea: 9 MB and 15–16 MB).
      - `shortcut: ultraviolet keeps three full grids of 112-byte cells (1.1 MB each at 200×50), most of the live heap; a renderer that diffs lines instead would save most of it, if client memory becomes a problem.`
  - **Width rules.** The client places every character by grapheme width, as `x/vt` does, so it lands in its pane column. Ultraviolet turns mode 2027 on where the terminal supports it (Ghostty does). On a terminal without it, a line holding "❤️" can be off by a column after it, since the terminal measures it narrower. tmux has the same limit.
  - A `proto.Run` carries text, not column positions, so the client must measure each grapheme with the same width rules as `x/vt` (ultraviolet's). For example, `x/vt` gives "❤️" (U+2764 + VS16) two columns where `wcwidth` gives one, and a mismatch shifts the rest of that line. If the two ever have to disagree, add start columns to runs (a protocol change).
- **Input travels as events, not bytes** (decided by the prototype spike, item 002).
  - The client receives ultraviolet's key, paste and mouse events (the types Bubble Tea v2 wraps). Prefix and bound keys become commands.
  - Everything else goes to the server as events: key events (code, text, modifiers), paste text, and mouse events translated to pane coordinates.
  - The server feeds them to the pane's emulator (`SendKey`, `Paste`, `SendMouse`), which encodes them according to the modes the app turned on: application cursor keys, bracketed paste, mouse modes. Only the emulator knows those modes, so encoding has to happen next to it.
  - **Keys are first reduced to what xterm sends** (`internal/term/keys.go`, item 009). Clients report combinations such as Shift+Tab, Alt+Ctrl+Backspace and Ctrl+2 as distinct keys (the client turns on the kitty protocol's disambiguation and xterm's modifyOtherKeys).
    - **`x/vt` v0.1.1 encodes some of them itself** (item 011): modified cursor, editing and function keys in xterm's `CSI 1;m` form, Shift+Enter, and Ctrl+Shift+letter.
    - **`keys.go` handles the rest,** which `x/vt` would send nothing or the wrong thing for:
      - Shift and Ctrl on Tab, Backspace and Escape (Shift+Tab is back-tab), and Alt+Ctrl+Backspace (`ESC ^H`);
      - Ctrl with digits and `/` (xterm's control codes);
      - numpad keys with Num Lock off, and lock-key bits;
      - keys legacy terminals lack, such as F13, which type nothing instead of U+FFFD;
      - characters of several code points (👍🏽, a flag, ❤️ from the emoji picker), which arrive as one key with the code `KeyExtended` and their text, and type that text (item 013).
    - `TestEveryKeyCombinationTypesSomething` checks every common key with every Shift/Ctrl/Alt combination, and `TestKeysTypeWhatXtermSends` pins the bytes.
  - **Mouse events** come with the windows-and-panes item, which first uses the mouse itself (focus, wheel). Forwarding them means capturing the mouse, which turns off the outer terminal's own text selection, so item 009's review moved them there.
  - **The prefix** is the backtick (`config.Prefix`, item 015). The client catches it before it would become an `input.key` event:
    - after it, `d` sends `client.detach`, and a second backtick types one;
    - any other key, Escape included, cancels and is dropped;
    - lock keys (Caps Lock, Num Lock) don't change it; Alt or Ctrl with a backtick is an ordinary key;
    - a paste arrives as one event and is never inspected, so pasted backticks reach the app.
  - Mouse events reach the app only if it enabled mouse mode; otherwise gomux uses them for focus and scrolling.
  - **The ESC/alt disambiguation delay** is 10 ms (`config.EscapeDelay`, item 014) on terminals without the kitty keyboard protocol. With it (Ghostty, kitty, WezTerm, iTerm2, foot, recent Alacritty), Escape arrives unambiguously and there is no delay.
    - Measured through tmux, which lacks the protocol: Escape reaches the pane 20 ms after it is sent, a letter 9 ms. With Bubble Tea's fixed 50 ms, Escape took 60 ms.
    - tmux's default is 10 ms since 3.5 (before, 500 ms was a well-known vim annoyance).
  - **Keys carry their base and shifted codes** when the terminal reports them (the client asks for the kitty protocol's alternate keys, item 012). So Ctrl+С on a Russian layout sends `^C`, and Alt+Shift+1 sends `ESC !`.
    - Only non-ASCII keys fall back to their base key, as in kitty. ASCII keys keep their own meaning on any layout: AZERTY's `'` sits where `4` is on a US layout, and Ctrl+4 would be `^\` (SIGQUIT).
- **Rejected: raw stdin pass-through.** The outer terminal encodes keys according to *its* modes, not the inner app's. Arrows in vim, paste markers and mouse coordinates would all need translating, which means re-implementing what the emulator already does.
- **Known limit:** `x/vt` v0.1.1 encodes keys the legacy way only, plus xterm's modified-key form. The kitty keyboard protocol is an upstream TODO (see "Later" in §5).

### 6.8 IPC protocol (`internal/proto`)

Implemented in item 003; `internal/proto/proto.go` is the reference.

- **Frame:** a 4-byte big-endian length followed by a JSON body, at most `proto.MaxFrame` (16 MiB).
  - The decoder is a trust boundary, so it is fuzzed (`FuzzRead`).
  - Any read error closes the connection; there is no resync.
- **Envelope:** `{"version":1,"type":"pane.create","request_id":"123","payload":{}}`.
  - `version` is the protocol version (`proto.Version`) and is on every message.
  - Request types are `noun.verb`. **A response repeats its request's `type` and `request_id`** and carries either a `payload` or `error{code, message}`. Server events carry a type and no `request_id`.
- **Handshake:**
  - The first client frame is `hello`, with payload `{"client_version": …}`; its envelope `version` is the client's protocol version.
  - The server replies `hello` with `{"server_version": …}`, or with `error{code:"version_mismatch"}` and closes the connection.
  - A first frame other than `hello` closes the connection.
  - Terminal size, TERM and environment are not in `hello`; they travel in the requests that need them (§6.6).
- **Compatibility:**
  - Unknown fields are ignored, so optional fields can be added within a version. Anything an older peer would misread bumps `proto.Version`.
  - **The frame format and the `hello` exchange must never change.** They are how any two gomux versions detect that they don't match.
  - After the handshake, a message carrying another `version` closes the connection.
- **Encoding:** JSON is written without HTML escaping, so `<`, `>` and `&` aren't inflated into 6-byte escapes.
- Input travels as events (§6.7): key events, paste text and mouse events, not raw bytes.
- **Sessions and input** (item 009):
  - `session.new` is a request; afterwards the connection is attached to the new session.
  - Events from server to client: `pane.screen` and `session.closed` (and `session.detached` since item 015). From client to server: `input.key`, `input.paste` and `client.resize` (and `client.detach`).
  - Events carry no `request_id` and get no reply. Events the server can't use (unknown, undecodable, or from a connection that isn't attached) are ignored.
  - Keys carry ultraviolet's numeric key codes and modifier bits, shared by the client and `x/vt`. Ultraviolet numbers them with `iota`, so `TestKeyCodesArePinned` pins them: an upgrade that moves them is a protocol change.
  - `Key` also has `shifted` and `base` (item 012): the key with Shift and its US-layout key, from terminals that report alternate keys. They are optional, so protocol 1 is unchanged.
  - Error codes: `version_mismatch`, `unknown_type`, `bad_request` (malformed or invalid) and `failed` (valid, but couldn't be carried out).
- **Attach, detach, kill and rename** (item 015, additions within protocol 1):
  - `session.attach {name, cols, rows}` attaches the connection to a session (no name: the one used last) and replies `{name}`, as `session.new` does. Any other connection showing it is detached first. A session being killed can't be attached, and attaching without a name skips it.
  - `session.new` gains `attach_existing`: attach to the session of that name if it exists, else create it (plain `gomux`). One request, so two at once give one session.
  - `session.kill {name}` replies once the session's programs are gone. `session.rename {name, to}` replies at once; names go through the same checks as `session.new`'s.
  - `session.detach {pane}` detaches every connection showing that pane's session (`gomux detach`, which finds the server through `$GOMUX`).
  - Events: `session.detached {name}` (server → client, with the session's current name) and `client.detach` (client → server, no payload). Every detach goes through the server, so a client never closes while it still counts as attached.
- `shortcut: screen updates are JSON too; if profiling shows encoding or bandwidth cost, add a binary frame type behind the same length prefix.`

### 6.9 Configuration (`internal/config`)

**Paths.** Resolve XDG variables manually. Do not use `os.UserConfigDir`: on macOS it returns `~/Library/Application Support`, and developers expect `~/.config`.

| What | Path |
|---|---|
| config | `$XDG_CONFIG_HOME/gomux/config.toml` → `~/.config/gomux/config.toml` |
| state (logs, recent projects, trusted workspaces) | `$XDG_STATE_HOME/gomux` → `~/.local/state/gomux` |
| data (external plugins) | `$XDG_DATA_HOME/gomux` → `~/.local/share/gomux` |

**Loading.**
- **Precedence:** built-in defaults < user config < project `.gomux.toml` (only its workspace, panes, tasks and plugins sections) < CLI flags.
- **Config is a Go struct with defaults filled in code**, and TOML decodes on top of it. `gomux config default` prints that struct, which makes it the documentation.
- **Unknown keys** produce a warning naming the key path (BurntSushi/toml `MetaData.Undecoded`), shown in the status bar and never fatal, so an older binary can still read a newer config.
- **Invalid values** (wrong type, unknown key name, missing shell) are errors with file:line. At startup the command fails with that error. On reload the previous config stays active and the error is shown.
- **Reload** applies keybindings, appearance and plugin settings. Running panes are not touched; a shell change applies only to new panes.

**The file is plain TOML:** `[section]` headers and `key = value` lines, like Ghostty's file. No JSON or YAML (the maintainer, 2026-12-03). Every key binding can be changed there, and the docs live on the site.

**Keybindings.**
- Keybindings map **command IDs** (the same IDs the palette uses) to keys. Key syntax: `ctrl-space`, `alt-h`, `shift-tab`, `f5`, a single character.
- **The prefix is one key, the backtick** (the maintainer, 2026-12-03; item 015). The keys after it are Neovim-style. Pressing it twice types a backtick.
  - It's unshifted on US and UK layouts, rare in commands, and every terminal sends it, over SSH and inside tmux too. GNU screen users have long used it.
  - ⌘ was rejected: Terminal.app, iTerm2, tmux and SSH never pass it to programs, ⌘ with a letter belongs to the terminal app, and Linux desktops take Super.
- Until config loading arrives, the prefix and the keys that exist are constants in `internal/config` (`Prefix`, `KeyDetach`).

The spec's sample config, trimmed of options a multiplexer cannot honor. `font_size` is gone because the host terminal owns fonts. `theme` styles gomux's own chrome, not app colors. `[keybindings]` holds the keys approved on 2026-12-03, each typed after the prefix; their names are settled with config loading (one name per action, matching the palette's IDs if possible).

```toml
[general]
shell = ""               # empty → $SHELL
default_session = "main"
scrollback = 10000
mouse = true

[appearance]
theme = "dark"
status_bar = true
pane_borders = true
rounded_corners = true

[keybindings]
prefix = "`"             # press it twice to type one
focus_left = "h"         # h j k l: move between panes
focus_down = "j"
focus_up = "k"
focus_right = "l"
resize_left = "H"        # H J K L: move the pane's border
resize_down = "J"
resize_up = "K"
resize_right = "L"
split_right = "v"        # like :vsplit
split_down = "s"         # like :split
zoom_pane = "z"
close_pane = "q"
new_window = "t"
next_window = "n"
previous_window = "p"    # window_1 … window_9 = "1" … "9"
rename_window = "r"
detach = "d"
switch_session = "S"
rename_session = "R"
command_palette = ":"
help = "?"
scroll_mode = "["

[plugins]
enabled = ["git", "sysmon"]

[plugins.git]
refresh_interval = 10
```

### 6.10 Project workspaces

- **`.gomux.toml`** lives in the project root. `gomux open <dir>` reads exactly `<dir>/.gomux.toml`; there is no upward search.
- **Session name** is `name` from the file, else the directory's basename. If a session with that root already exists, `open` attaches to it. Otherwise it creates the session from the file, resolving paths relative to the file. With no file, it creates a plain session in that directory.
- **Trust:** a cloned repo must never run commands on its own. The first `open` of a file, and any `open` after its contents change, lists the commands it will run and asks y/N. Approvals are stored as path + SHA-256 in `~/.local/state/gomux/trusted.toml` (the same idea as `direnv allow`).
- **Pane commands are typed into an interactive shell** rather than run as the pane's process. When `go test ./...` finishes, the pane stays open with its output, and ↑ reruns it.
- **Schema** (from the spec): `name`; `[workspace] layout, working_directory`; `[[panes]] name, command`; `[plugins] enabled`; `[tasks]` for the tasks plugin. `layout` must name one of the built-in layouts.
- **Shared project files:** pane commands are typed into each user's own shell. A file shared by a team should use commands valid in every shell (`go test ./...`), not shell-specific syntax; zsh's `$((…))`, for example, breaks for fish users.

### 6.11 Command registry and palette

- **One registry in the server.** Each command has an ID (`pane.split-right`), a title and a handler. Core actions and plugin commands register there. Keybindings and the palette both refer to command IDs, so plugins never couple to the client.
- **The client fetches the command list** and adds its own few local actions (scroll, copy mode, open palette). Running a command sends `command.run{id, args}`.
- **Fuzzy matching** is simple subsequence scoring, with no dependency.

### 6.12 Plugins

**Built-in plugins** are Go code compiled into the binary. Start with this interface and grow it only when a plugin needs more:

```go
type Plugin interface {
    Name() string
    Run(ctx context.Context, h Host) error // returns when ctx is canceled
}
```

- **`Host`** lets a plugin set status-bar segments, register commands, open a pane running a command, and read its config section.
- **Lifecycle:** the manager runs each enabled plugin per session, scoped to that session's workspace root. Its context is canceled on disable, session close or reload. Panics are recovered and logged, and the plugin is marked failed while the core carries on.
- **Polling** happens only at the configured `refresh_interval`, and is paused while no client is attached.
- **Prefer existing CLIs over SDKs and custom UIs.** If a CLI is missing, the plugin shows nothing and logs once.
  - **git:** `git status --porcelain=v2 --branch`, with no go-git.
  - **docker:** `docker ps --format '{{json .}}'`, with no Docker SDK. Logs open a pane running `docker logs -f <id>`, and start/stop are palette commands.
  - **sysmon:** gopsutil for CPU, memory, disk and network without cgo.
  - **tasks:** `[tasks]` in `.gomux.toml` (`test = "go test ./..."`). "Run task: test" runs in a dedicated pane that is reused on rerun, and the pane border shows the last exit status.

**External plugins** (Phase 8, wazero; build only once the built-ins have proven the `Host` API):
- **Install** by placing a directory at `~/.local/share/gomux/plugins/<name>/` containing a `plugin.toml` manifest (name, version, `api_version`, entry `.wasm`, permissions). There is no registry and no remote install.
- **Permissions:** everything is denied by default. Permissions are explicit host capabilities (`status`, `commands`, `panes.open`, `exec:<binary>`, `fs.read:workspace`, …), shown to the user when they enable a plugin. A plugin gets no WASI filesystem or network unless a permission grants it.
- **Limits:** a memory cap (wazero memory limit) and per-call timeouts through context cancellation.
- **ABI, decided by a spike:**
  - (a) a WASI command module that exchanges the same JSON messages as `internal/proto` over stdin/stdout (language-agnostic);
  - (b) exported functions over shared memory.
  - Prefer (a) unless latency rules it out.

### 6.13 Logging

- The server logs through slog's TextHandler to `~/.local/state/gomux/server.log`; with `--foreground` it logs to stderr. Set the level with `--log-level` or `GOMUX_LOG_LEVEL`.
- **Logged:** server start and stop, client connect and disconnect, pane spawn (command, pid) and exit (status), PTY errors, plugin lifecycle.
- **Never logged:** pane I/O, environment values, palette input.
- `shortcut: the log is truncated at server start when over 10 MB; add rotation if anyone needs history.`

## 7. Tech stack

| Need | Choice | Why / notes |
|---|---|---|
| PTY | `github.com/creack/pty` v1.1.24 | De facto standard, pure Go, Linux/macOS/BSD. No Windows, which matches the non-goal. Its `v2` tag (2023) never became a release; v1 is the maintained line.<br>The master is opened per OS: through Go's poller on Linux (closing it wakes a blocked reader), but as a blocking descriptor on macOS (closing it is postponed while a read is pending). That's why panes are killed by process-group signals (§6.6). |
| VT emulation | `github.com/charmbracelet/x/vt` v0.1.1 | **Chosen by the prototype spike (item 002); added in item 008; v0.1.1 since item 011.** Brings in `ultraviolet`, `x/ansi` and a few small indirect modules, all pure Go. MIT, maintained by Charm, and shares its cell model (`ultraviolet`, `x/ansi`) with the client.<br>• Passed every headless fixture: truecolor, alternate screen, scroll regions, wide characters and emoji, replies to DA, cursor-position and OSC 11 queries.<br>• Passed both security fixtures: it ignores title reports and clipboard reads.<br>• Encodes keys, paste and mouse by the app's modes.<br>• Worked with sh, dash, bash, zsh, fish, vim, nvim, lazygit, btop and less.<br>Caveats are in §6.3. Measured in items 010 and 011:<br>• v0.1.0 took about 6–8 MB/s of scrolling output: ultraviolet's `Buffer.DeleteLineArea` scrolls by copying every cell instead of moving whole lines.<br>• v0.1.1 (2026-11-30) moves whole lines and takes about 92 MB/s. 100 MB through a real 200×50 pane takes 3.5 s instead of 15.2 s, about what the program producing it needs on its own. It also encodes modified keys itself (§6.7).<br>• Item 011 reviewed v0.1.1's whole diff before adopting it, one day after its release: same license and dependencies, and upstream's randomized test checks its fast paths against the plain code.<br>• v0.1.1 keeps up to 4,096 grapheme clusters per emulator in a cache, each at most one 32 KB PTY read (§13).<br>• Both versions give the alternate screen its own scrollback with no API to turn it off (§6.6).<br>• Each emulator reserves a 4 MB buffer for OSC and DCS payloads, which also caps their size. Its pages are never touched, so it counts against the heap but not real memory (0.65 MB resident per 80×24 emulator). Rejected: `vito/midterm` (breaks on emoji, doesn't answer OSC 11, has no key encoder, not goroutine-safe) and `hinshun/vt10x` (unmaintained since 2022). |
| Client UI | `github.com/charmbracelet/ultraviolet` (2026-10-08, item 014), already in the binary for `x/vt` | **Item 014 replaced Bubble Tea v2,** which the spike chose and item 012 used, with the library under it.<br>• **What stays the same:** the key events, the diffing renderer and the terminal handling.<br>• **What goes:** Bubble Tea's string round trip (a styled string parsed back into cells every frame) and its 60 fps render timer.<br>• **Measured in item 014:** no idle CPU (Bubble Tea: 50 ms every 10 s), half the CPU and a sixth of the garbage per frame, and a configurable escape delay (Bubble Tea's is fixed at 50 ms). Memory barely moved (§6.7).<br>• Bubble Tea had moved ultraviolet to 2026-10-08 and `x/ansi` to v0.11.9; both stay, and `x/vt`'s suite and the pinned key codes were checked on them.<br>• Ultraviolet has no tagged releases, so it is pinned by pseudo-version.<br>• Lipgloss v2 (whose `Width`/`Height` include the border) is decided when gomux's chrome arrives. |
| Peer credentials | `golang.org/x/sys` v0.50.0 | Added in item 004. The Go team's own pure-Go extension of `syscall` (no cgo), also used by ultraviolet. The standard library has no peer-credential call on macOS. |
| Config | `github.com/BurntSushi/toml` | `MetaData.Undecoded()` provides unknown-key warnings. |
| System stats | `github.com/shirou/gopsutil` | Cross-platform without cgo. Imported only by the sysmon plugin. |
| WASM plugins | `github.com/tetratelabs/wazero` | Pure Go, no cgo. Phase 8 only. |
| Stdlib | `log/slog`, `flag`, `net` (unix), `encoding/json`, `encoding/binary`, `testing` | About a dozen subcommands don't need cobra; shell completions are written by hand. No testify. |
| Release (build-time only) | GoReleaser (bundles nFPM) | One config produces every package format (§10). |
| Lint | `go vet` + `staticcheck` | |

## 8. Requirements

- **Platforms:**
  - Tier 1, tested in CI: Linux and macOS on amd64 and arm64.
  - FreeBSD doesn't build yet: `internal/sock` has peer-credential code only for Linux and macOS. It would need a `peer_freebsd.go`, and isn't promised.
  - Windows is a non-goal.
- **Build:**
  - Every release binary is built with `CGO_ENABLED=0`, which gives static binaries and trivial cross-compiling. Every dependency must stay cgo-free.
  - The `go` directive in `go.mod` stays at the minimum version actually needed, because AUR and Homebrew source builds use the distro's Go.
- **Runtime:**
  - **Required:** nothing.
  - **Optional:** the `git` and `docker` CLIs, for their plugins.
  - **Host terminal:** UTF-8 and 256 colors; truecolor recommended.
- **Any shell.** gomux runs whatever shell or program the user picks and never depends on shell syntax or shell-specific integration.
  - The shell is `general.shell`, else `$SHELL`, else `/bin/sh`.
  - The shell matrix (`internal/term/shells_test.go`, item 008) runs every installed shell as a login shell in a pane with a fresh `HOME`: sh, dash, bash, zsh, fish and nushell. Shells named in `GOMUX_REQUIRE_SHELLS` must be present.
  - CI installs zsh and fish on ubuntu, and fish and nushell on macOS, and sets `GOMUX_REQUIRE_SHELLS` next to the install step, so nushell runs on macOS CI only.
- **Non-functional targets** (measure, don't assume):
  - An idle server uses about 0% CPU: no timers fire when nothing changes and no client is attached.
  - An attached client uses no CPU while nothing changes: it draws only when a screen arrives (item 014). Its memory is 9 MB idle and 14 MB with btop at 200×50. Under 10 MB stays the goal (§6.7's shortcut).
  - Typing feels no slower than in the bare terminal.
  - `yes` or `cat` of a 100 MB file in one pane keeps the UI responsive and other panes unaffected, and memory stays bounded by the scrollback setting.
  - `kill -9` on a client never affects sessions. A dead server never leaves the user's terminal in raw mode.

## 9. Roadmap

This is the spec's phase order with four deliberate changes, marked ⚠. Each phase ends with its exit criteria met and `go test -race ./...` green.

0. **Repo hygiene.** ✓ Done (item 001).
   - LICENSE, README.
   - `main` moved to `cmd/gomux/`, so `go install …/cmd/gomux@latest` names the binary `gomux`; with `main` in `cmd/` it would be named `cmd`.
   - CI on ubuntu and macOS: gofmt (added in item 005), vet, staticcheck, `test -race`, `govulncheck`, plus a weekly scheduled run.
   - `.goreleaser.yaml` with a snapshot build in CI, so packaging never rots.
- **Prototype spike.** ✓ Done (item 002; throwaway branch, deleted).
  - One process: a shell in a PTY, drawn through `x/vt` inside a Bubble Tea box.
  - Chose `x/vt`, Bubble Tea v2 and event-based input (§6.7, §7), and found the `x/vt` caveats in §6.3.
  - ⚠ Moved ahead of Phase 1 from the spec's Phase 2. These are the biggest unknowns, and the server is built on their answers.
1. **Foundation.** ✓ Done (items 003 and 004).
   - Config paths; proto framing and handshake.
   - Socket permissions, peer check, stale-socket handling.
   - `server --foreground`, `kill-server`, `ls`.
   - The server is started by hand in this phase. Autostart comes with the first session (the `gomux new` item), because only session-creating commands start a server (§6.1).
   - Config *defaults* moved to the first item that adds a config key: there was nothing to default yet.
   - Exit, met: `ls` round-trips ("no sessions"); `kill-server` stops the server and removes the socket; `ls` with no server prints "no server running"; a version mismatch fails cleanly, and `kill-server` stops a mismatched server.
2. **Terminal engine.**
   - Built on `x/vt` with event-based input (§6.7, §7).
   - ✓ PTY spawn, I/O, resize, exit, kill: item 006 (`internal/term`).
   - ✓ Server-side screen state and the shell matrix (§8) in CI: item 008 (`term.Pane`, `proto.Screen`).
   - ✓ Sessions in the server (`session.new`, screen streaming, input events): item 009, split from the `gomux new` item at review.
   - ✓ Cheaper snapshots and no unused scrollback: item 010.
   - ✓ `x/vt` v0.1.1, with `keys.go` reconciled with its new key encoding: item 011.
   - ✓ A single pane drawn from those snapshots by a client, plus server autostart and the `gomux new` command: item 012.
   - ✓ Typing characters of several code points: item 013. The client on ultraviolet instead of Bubble Tea: item 014.
   - Exit: nvim, btop and fish are usable in one pane, resize works, and no zombie processes are left.
     - Checked automatically by `TestAppsRunInsideNew` (nvim and btop, where installed) and the shell matrix.
     - Checked by hand by the maintainer in Ghostty.
   - ⚠ VT emulation moves here from the spec's Phase 5. Splits and reattach both need server-side screen state, so they cannot be built on raw byte forwarding. Phase 5 hardens the emulator.
3. **Sessions.** ✓ Done (items 012 and 015).
   - new (with server autostart), ls, attach, detach, kill, rename; multiple sessions; the detach keybinding; `GOMUX` environment variables; the nested-attach guard.
   - Exit, met: close the terminal, reattach, and the process is still running with its screen intact (`TestSessionOutlivesItsTerminal`).
4. **Windows and panes.**
   - The layout package; split, close, navigate, resize, zoom; windows; status bar; mouse focus and scroll.
   - The rest of the approved keys (§6.9), and the session keys `S` (switch) and `R` (rename), which need drawing over the pane. Its brief also proposes when the which-key popup and the help screen come (§5).
   - → **Release v0.1.0** (§10, the "day one" channels).
5. **Terminal reliability.**
   - Scrollback and copy mode with OSC 52; multiple clients.
   - Scrollback memory: `x/vt` keeps scrollback as full rows of 112-byte cells, so 10,000 lines of a 240-column pane take about 270 MB (measured in item 009). Bounded, but worth trimming.
   - Alternate-screen and wide-character edge cases, query replies, focus-event passthrough.
   - Terminal restoration on crash; throughput (`yes`, large `cat`): `x/vt` v0.1.1 takes about 92 MB/s of scrolling output, and a pane keeps up with the program writing it (item 011, §7).
   - Cap the length of grapheme clusters from pane output (§13).
6. **Configuration and workspaces.**
   - Full TOML schema, validation, reload, keybinding remapping, themes.
   - `.gomux.toml`, `gomux open`, trust, built-in layouts, recent projects.
7. **Built-in plugins.**
   - Plugin manager, then git, sysmon, docker and tasks.
   - ⚠ The command registry and palette move here from Phase 9, because plugins expose their actions through them.
8. **External plugins.**
   - wazero, manifests, permissions, ABI.
   - ⚠ Build only after Phase 7 has shown the `Host` API is stable and someone needs a plugin the built-ins can't cover.
9. **Polish.**
   - Hint overlay, activity and bell indicators, profiling, docs and man page.
   - The hosted apt repo and the homebrew-core submission (§10).

## 10. Packaging and distribution

Target installs: `brew install`, `yay -S` / `paru -S` (AUR helpers that wrap pacman), `pacman -U`, and `apt install`. What each channel actually takes:

**One pipeline builds everything.** Pushing a SemVer tag (`vX.Y.Z`) runs GoReleaser in GitHub Actions. It produces:
- static binaries for linux and darwin on amd64 and arm64;
- `.tar.gz` archives containing the binary, LICENSE, README, man page and completions;
- `checksums.txt`;
- `.deb`, `.rpm`, `.apk` and Arch `.pkg.tar.zst` packages via nFPM.

**Versioning.** The version is set with `-ldflags "-X main.version=…"`, falling back to `debug.ReadBuildInfo()` for `go install` builds. `gomux --version` prints the binary version and the protocol version.

**Before the first release:**
- ✓ LICENSE: MIT (homebrew-core, the AUR and Debian all expect an OSI license).
- ✓ `main` at `cmd/gomux/`.
- Confirm the name `gomux` is free in homebrew-core, the AUR and the Debian/Ubuntu archives.
- A man page and bash/zsh/fish completions in the repo, shipped in every package.

**Channels:**

- **Homebrew** (macOS and Linux). *Day one.*
  - `brew install R7rainz/tap/gomux`. GoReleaser pushes the formula or cask to `R7rainz/homebrew-tap` using a token with write access to that repo.
  - GoReleaser has deprecated `brews` (formulae) in favor of `homebrew_casks`; check its current docs.
  - Prebuilt macOS binaries installed as a cask can hit Gatekeeper quarantine unless notarized, which needs a paid Apple Developer account. A formula that builds from source avoids this.
  - homebrew-core comes later and needs notability (star, fork and watcher thresholds), a stable release, a source build and a `test do` block.
- **AUR** (yay, paru). *Day one.*
  - `yay -S gomux-bin`. GoReleaser's `aurs` publishes the `gomux-bin` PKGBUILD, which needs an AUR account and an SSH key stored as a CI secret.
  - A source package `gomux` (`makedepends=(go)`) follows Arch's Go packaging guidelines: `-trimpath -buildmode=pie -mod=readonly -modcacherw`.
  - `gomux-git` is optional.
- **pacman official repos.** *Not in our control.*
  - Getting into `[extra]` needs an Arch package maintainer to adopt the package once it is popular.
  - Until then, users have the AUR or the `.pkg.tar.zst` attached to each release (`sudo pacman -U <url>`).
- **apt** (Debian and Ubuntu).
  - *Day one:* a `.deb` on each GitHub release (`sudo apt install ./gomux_<ver>_amd64.deb`).
  - *When users ask:* a signed apt repo so `apt install gomux` and upgrades work. Either a hosted service with an OSS plan (e.g. Cloudsmith; check current terms) or self-hosted aptly/reprepro on GitHub Pages, both signed with a GPG key.
  - Official Debian/Ubuntu archives need a sponsor and every Go dependency packaged separately, so they are long-term only. A Launchpad PPA builds offline from vendored source; possible but heavy, so skip it.
- **Free from the same pipeline:** `.rpm` (dnf, zypper), `.apk` (Alpine), plain tarballs, and `go install github.com/R7rainz/gomux/cmd/gomux@latest`.
- **Skip:**
  - Snap: a multiplexer needs classic confinement, which needs manual store approval.
  - Flatpak: the sandbox fights PTYs and spawning host shells.
  - `curl | sh` installers.
  - nixpkgs: the community can add it.

**Package contents:**
- `/usr/bin/gomux` and `/usr/share/man/man1/gomux.1.gz`.
- Completions in the vendor directories: `/usr/share/bash-completion/completions/gomux`, `/usr/share/zsh/site-functions/_gomux`, `/usr/share/fish/vendor_completions.d/gomux.fish`.
- The license in `/usr/share/licenses/gomux/` (Arch) or `/usr/share/doc/gomux/copyright` (Debian).
- No systemd unit and no post-install scripts. The server starts on demand per user, and a package upgrade never restarts a running server (§6.1).

**CI secrets:** `GITHUB_TOKEN`, a Homebrew tap token, the AUR SSH key, and later a GPG key for the apt repo and for signed checksums.

## 11. Open decisions

Resolve each one, then record the answer in the section it affects.

1. Resolved in item 015: the prefix is one key, the backtick (§6.9).
2. Resolved in item 009: the server exits when its last session ends, like tmux (§6.1).
3. Size policy for multiple clients, with Phase 5's multiple clients (assumed: latest active client wins). Until then attaching takes a session over (item 015) → §6.6.
4. External plugin ABI (Phase 8 spike) → §6.12.

## 12. Work items and briefs

Every feature, fix or chore is a **work item** with a number and a title. Each one gets a written brief that the user approves **before any code is written**.

**Naming.**
- Title: `NNN — Title`, with a zero-padded sequence number, e.g. `006 — PTY and process lifecycle`.
- Brief: `docs/briefs/NNN-kebab-title.md`, copied from `docs/briefs/TEMPLATE.md`.
- Branch: `<type>/NNN-kebab-title`, e.g. `feat/006-pty-lifecycle`.
- One work item = one branch = one PR. A roadmap phase splits into several work items, each small enough to review in one sitting.
- **Numbers are given when the brief is written.** Planned work is referred to by name ("the screen-state item"), so inserting an item never renumbers the plan.
- **Where the brief is committed:** for feature work (items that get a PR), the approved brief is the PR's first commit, so the plan and the code are reviewed together. Setup and docs items commit their brief straight to `main`.

**Status** is the `Status:` line at the top of each brief: `Draft → Approved → In progress → Done` (or `Dropped`). List all of them with `grep -H '^Status:' docs/briefs/*.md`.

**Every work item goes through these steps:**
1. **Brief.** Read the code the item touches, then fill in every section of the template and set `Status: Draft`. The brief describes this codebase, not a generic design.
2. **Review.** Walk the user through it: what the feature does, each flow, the concepts involved, what is needed, the risks. Answer questions and revise.
3. **Approval.** Only the user approves. Set `Status: Approved` only after they say so explicitly. No code before that.
4. **Implement** to the brief, committing as in §14. If the design has to change, stop, update the brief, and get the change approved.
5. **Verify:** the brief's test plan, `go test -race ./...`, and the security checks in §13.
6. **Close:** set `Status: Done`, record any deviation in the brief, update this file if scope or architecture moved, update the README's Status section if what users can do changed: its v0.1 checklist, the progress bars (filled cells = done ÷ total, rounded) and the roadmap table (asked by the maintainer in item 012), then push the branch and open the PR (§14).

**What a brief must make clear** (the template has a section for each):
- What the feature does from the user's side, and what it deliberately doesn't.
- The concepts needed to understand it (e.g. PTY master/slave, process groups, SIGWINCH), each in a few plain sentences with a pointer to read more.
- Every flow, step by step: the happy path, error paths, shutdown and cleanup, and which process and goroutine does each step.
- What is needed: packages and files touched, new types, protocol messages, config keys, dependencies (with why) and external tools.
- Design decisions and the alternatives that were rejected.
- Security: the trust boundaries it touches and how each is handled (§13).
- The test plan and "done when" criteria.

**Small changes** (a typo, a dependency bump, a one-line fix with no new behavior and no trust boundary touched) still get a number and title. They may use the short brief at the end of the template.

## 13. Security checks

Security is checked at fixed points, not when someone remembers.

| When | Check |
|---|---|
| Every brief | The Security section names each trust boundary touched and how it is handled. "None" needs a reason. |
| Every PR | `govulncheck ./...` is clean and the PR body has a Security line. A change that touches a trust boundary also gets a `/security-review` pass before the PR opens. |
| End of each roadmap phase | `/security-review` over the phase's changes. Fuzz the protocol decoder and the config/workspace parsers for longer (`-fuzztime 5m`). Review new dependencies (maintenance, license, what they pull in). Record findings in the phase's last brief. |
| Before every release | `govulncheck`, a dependency review, and a permission check: socket 0600, its directory 0700, state files 0600. Confirm the logs contain no pane content or environment values. |
| CI | Every push: `gofmt`, `govulncheck`, `go vet`, `staticcheck`, `go test -race`. Weekly: a scheduled `govulncheck`, so new CVEs in dependencies show up without a push. |

**Trust boundaries in gomux** (what the checks look at):
- **The socket.** Other local users are kept out by the 0600/0700 permissions, the refusal of unsafe directories, and the peer-UID check in both directions (§6.1). Malformed or oversized frames hit the size limit and the fuzzed decoder, and bad input never panics the server. Sizes a client sends for panes are capped at 1000 columns × 500 rows before they reach an emulator, which allocates cols × rows cells (about 119 MB at the cap; item 009). Each client's outbox is bounded (one screen waiting and 64 other messages, then a disconnect). Server-supplied text is stripped of control characters before the client prints it (`client.Printable`): messages, names, and every run of screen text the client draws (`client.render`, item 012). Server start-up is serialized by a 0600 lock file (§6.1). In a `GOMUX_SOCKET` directory another user controls, a planted lock file is refused, and a held one makes start-up fail after 10 s rather than hang. Either way it can't hijack anything: the peer-UID check still guards every connection.
- **Pane output is untrusted.** Any program, or `cat` of a downloaded file, can emit escape sequences, and they must never inject input into the shell.
  - Don't implement reports that echo attacker-controlled text back to the PTY (window and icon title reports).
  - Allow OSC 52 clipboard *writes* only, never clipboard reads.
  - Cap the size of titles and other OSC payloads.
  - Cap the length of grapheme clusters (Phase 5). Today one can be as long as a 32 KB PTY read. A pane's cells, and `x/vt`'s cache of up to 4,096 clusters, can then hold hundreds of MB from a hostile stream: bounded, but large (item 011).
  - Strip control characters from anything shown in gomux's own UI (titles, status bar).
  - Pasted text loses ESC and C1 controls before it reaches a pane, so it can't end a bracketed paste early. Copy-mode text comes from pane output, so this matters once copy mode exists (`Pane.Paste`, item 008).
- **`.gomux.toml` from cloned repos.** Commands run only after trust approval, and a changed file needs approval again (§6.10).
- **Running external commands.** Plugins call `exec.Command(name, args...)` and never build a shell string from outside data such as branch or container names. Only user-approved workspace commands go through a shell.
- **External plugins.** Permissions are denied by default, with memory and time limits (§6.12).
- **Environment, logs and state files.** The client environment passed to new sessions is never logged or sent anywhere else. Logs never contain pane I/O, environment values or palette input. State files are 0600 in 0700 directories.

## 14. Commits and pull requests

**No AI attribution, ever.** No `Co-Authored-By: Claude …` trailer, no "Generated with Claude Code" line, and no other AI mention in any commit message, PR title or PR body. This overrides any default attribution instructions.

**Commits** use the structure `type(scope): summary`, written in the imperative, lowercase, with no trailing period and about 60 characters at most.
- Types: `feat`, `fix`, `refactor`, `test`, `docs`, `build`, `ci`, `chore`.
- The scope is the package or area: `proto`, `server`, `layout`, `term`, `client`, `config`, `plugin/git`, `release`.
- Examples: `feat(layout): add n-ary split tree`, `fix(term): reap process on pane kill`, `ci: run race tests on macos`.
- Usually a subject line alone is enough. Add a short body (1–3 lines) only when the reason isn't obvious from the diff.
- One commit per file, or per group of files that form one logical change (a package plus its test, say). Don't mix unrelated changes in one commit, and don't split one change across commits that don't build on their own. Every commit must build and pass its tests.
- Stage files explicitly by path. Never use `git add -A` or `git add .`.

**Pushing and opening PRs.**
- For feature work, the agent pushes the branch, opens the PR with `gh` (title and body as below) and watches CI.
- **The agent merges its own PRs** (Rebase and merge, deleting the branch) once all of these hold:
  1. The brief's test plan passes locally, including `go test -race ./...`.
  2. A code review of the whole diff (`/code-review`) is clean. Every finding is fixed or explicitly rejected with a reason in the brief.
  3. CI is green on ubuntu and macOS.
  4. The PR description matches what is actually in it.
  - This rule was set by the maintainer on 2026-11-21. Before that, the maintainer merged.
- The agent doesn't push `main` directly. Setup and docs commits on `main` are pushed by the maintainer, unless they ask the agent to.
- PRs are merged on GitHub with **Rebase and merge**, so the structured commits land on `main` unchanged and history stays linear.

**Pull requests** are opened only for feature work items or when the user asks. Setup and docs-only changes are committed straight to `main`. A PR is scoped to one issue or work item.
- Title: same structure as commits.
- Body: short and precise, enough to understand the change without extra explanation.
  - **What:** 1–3 bullets on what changed.
  - **Why:** one line, linking the brief (`docs/briefs/NNN-….md`) and the issue if there is one (`Closes #N`).
  - **Testing:** how it was verified (commands run, apps tried manually).
  - **Security:** boundaries touched and how they were checked, or `none` with a reason.
  - **Notes:** only if needed (breaking change, follow-up, decision recorded in CLAUDE.md).

## 15. Testing

Set in item 007. Every change ships with tests organized this way.

**Where tests live:**

| What | Where |
|---|---|
| Unit tests | Next to the code, in the same package (`foo.go` → `foo_test.go`), so they can reach unexported names |
| End-to-end tests | Only in `cmd/gomux`, against the real binary built with `-race` (`setup` in `main_test.go`) |
| Fuzz tests | `fuzz_test.go` in the package, with seeds added through `f.Add` (CI replays them) |
| Shared helpers | Only `internal/testutil`. Production code never imports it (`TestNotLinkedIntoGomux`). Don't copy a helper into a second package: move it there |

**`internal/testutil`:**
- `SocketDir(t)`: a short, private (0700), auto-removed directory under `/tmp` for Unix sockets. macOS limits socket paths to 104 bytes, and `t.TempDir()` is longer.
- `Eventually(t, timeout, what, cond)`: polls until `cond` holds. Call it from the test's own goroutine.
- `Buffer`: a goroutine-safe buffer for output written by one goroutine while the test reads it.

**How tests are written:**
- **Name a test after the behavior it proves** (`TestKillSweepsGroupAfterMainDies`), not after the function under test.
- **Go table-driven** once there are three or more similar cases.
- **No fixed sleeps for synchronization.** Wait with `testutil.Eventually` or for a marker the program prints (`echo ready`). The one allowed sleep is an **observation window**: when a test must prove something does *not* happen (no output after `Done`), it watches for a fixed time and says so in a comment.
- **Programs started by tests are `/bin/sh` scripts**, deterministic on every machine. The exception is a test whose point is a real shell, such as the shell matrix (§8).
- **Every bug fix comes with a regression test that is shown to fail without the fix**, by running it against the old code before committing.
- **Don't signal readiness through output the code under test may drop.** For example, a `Term` discards output after `Done`. Use a flag file the program creates (`: > "$flag"`) and wait for it with `testutil.Eventually` (item 007 fixed a flake caused by exactly this).
- **Concurrency code** (anything with goroutines, signals or sockets) also runs with `go test -race -count=5` before its PR, and **under CPU load** (`for i in $(seq 12); do (yes > /dev/null &); done`, then `pkill -x yes`). CI runners are slower than a laptop, and load is how their races show up locally.
- **When a refactor touches tests,** compare the list of passing test names before and after; no test may disappear.
