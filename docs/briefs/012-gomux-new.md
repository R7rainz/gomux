# 012 — `gomux new`: autostart and the first client

Status: Done
Phase: 2 (CLAUDE.md §9)
Branch: `feat/012-gomux-new`. Feature work, so it gets a PR (CLAUDE.md §14); this brief is the PR's first commit.
Issue: none

Approved 2026-12-01 ("go with your recommendations, approved"), with the decisions in Open questions.

## What it does

**This is the first item you can actually use.** In any terminal:

```
$ gomux new            # or: gomux new api -c ~/code/api
```

- **gomux starts its server** if none is running.
- **It creates a session running your shell** (`$SHELL`, as a login shell, with your environment, in your directory; item 009).
- **Your terminal becomes that pane.** It fills the window, you type into it, resizing the window resizes the pane, and paste works. nvim, btop, lazygit and fish run in it.
- **When the shell exits,** gomux prints `[exited]` and gives your terminal back exactly as it was. When that was the last session, the server stops too.

It also brings:
- **Ctrl on non-Latin layouts and Alt+Shift+digit** (item 009's review, finding 5). Ctrl+С on a Russian layout sends Ctrl+C, and Alt+Shift+1 sends `ESC !`.
- **A fix for a start-up race.** Two servers starting at the same moment can leave one running forever, unreachable (Design, decision 2).
- **Startup errors no longer disappear.** A server started in the background now writes them to its log, and `gomux new` says where to look.
- **Fewer outer-terminal variables in panes** (CLAUDE.md §1, "terminal identity"). The ones iTerm2, kitty, WezTerm and Windows Terminal set are removed, along with tmux's, screen's and zellij's own.
- **No half-drawn frames.** While an app draws a "synchronized" frame (mode 2026, which nvim uses), its pane's screen is held back until the frame is complete, with a 1 s cap, as tmux does (decision 9).

**Out of scope:**
- **`attach`, `detach`, `kill`, `rename`,** and the detach key: the sessions item (Phase 3), next. Until then, a session whose terminal you close keeps running, shows in `gomux ls`, and can only be ended with `gomux kill-server` (Open questions, 2).
- **Plain `gomux`** (attach to the default session, creating it if missing). It needs `attach` and config defaults, so it moves to the sessions item. It still prints the usage.
- **The prefix key and keybindings, mouse, windows, splits, borders and the status bar** (Phases 3 and 4). That is also why Lipgloss isn't added yet.
- **Your terminal's default colors in panes:** the terminal-colors item.
- **Surviving a quit of the terminal app on macOS 27, if it turns out to be needed** (Open questions, 1).

## Concepts

- **Raw mode and the alternate screen.** Normally the terminal driver edits a line before a program sees it, and turns Ctrl+C into a signal. In raw mode every key goes straight to the program. That's how Ctrl+C reaches the shell in the pane instead of killing gomux. The alternate screen is a second screen full-screen apps draw on; leaving it brings back what was there before. Both must be undone on every exit path. Read more: `man termios` (`cfmakeraw`).
- **Daemonizing by re-exec.** Go can't `fork()`, so the client starts the server as a new process (`gomux server`) in a session of its own (`setsid`), with stdin, stdout and stderr on `/dev/null`. Its working directory is `/`, so it never keeps a directory busy. It then outlives the terminal: closing the window hangs up the terminal's session, which the server is no longer in (CLAUDE.md §6.1).
- **macOS 27 coalitions.** macOS groups an app and every process it starts into a "coalition". `setsid` doesn't leave it. On macOS 27, quitting the app (Cmd-Q) can make launchd kill the whole coalition, servers included. tmux has the same problem (tmux#5465). Whether it happens seems to depend on a System Settings switch (Open questions, 1). Read more: herdr#4920, tmux#5465.
- **A lock file with `flock`.** A process takes an exclusive lock on a file; a second one waits until the first lets go, and the kernel releases the lock if its holder dies. tmux serializes server start-up this way. Read more: `man 2 flock`.
- **Bubble Tea v2.** A Go TUI framework. The program keeps a model; `Update` receives messages (keys, pastes, window sizes, and our own screen messages) and `View` returns what the screen should look like. Its renderer compares that with the last frame and writes only the cells that changed. It wraps each frame in *synchronized output* (mode 2026) when the terminal supports it, so the frame appears at once instead of tearing. Read more: `charm.land/bubbletea/v2`.
- **The kitty keyboard protocol.** An opt-in mode in which the terminal reports keys unambiguously (Escape is no longer the first byte of Alt+key) and, on request, the key's base and shifted codes. Bubble Tea turns on basic disambiguation by default. Read more: sw.kovidgoyal.net/kitty/keyboard-protocol.

## Flows

```
 your terminal ◀──draws── gomux client (Bubble Tea) ◀── pane.screen ──┐
       │                        │                                     │
       └──keys, paste, size──▶ Update ── input.key / input.paste ──▶ gomux server ──▶ pane (your shell)
                                         client.resize                (items 006–011)
```

### Happy path: `gomux new [name] [-c dir]`

1. **Client, `cmd/gomux`:**
   - Refuses inside a pane of the same server (`$GOMUX` names the socket it would use) unless `--force` is given, with tmux's advice: sessions should be nested with care; unset `GOMUX` to force. A pane of a different server, through another `GOMUX_SOCKET`, may run it.
   - Refuses when stdin or stdout isn't a terminal.
   - Makes `-c dir` absolute; the default is the current directory.
   - Reads the terminal's size.
2. **Client, connecting:** dials the socket.
   - **On `ErrNoServer`, it autostarts** (decision 1). It runs its own executable as `gomux server`, `setsid`, in `/`, stdio on `/dev/null`, with the client's environment.
   - It then keeps dialing every 10 ms for up to 5 s. If the server process exits first, it stops and reports the failure (Error paths).
3. **Server, `sock.Listen`** (decision 2):
   - Takes an exclusive `flock` on `<socket>.lock` (0600, beside the socket) while it checks for a stale socket, binds and listens, then lets go.
   - A second server starting at the same moment waits for the lock, then finds the first one answering and exits ("already running"). Its client connects to the first.
4. **Client:** sends `session.new` with the name, directory, size and `os.Environ()`. The server starts the shell and replies with the session's name (item 009).
5. **Client, starting Bubble Tea:**
   - The view uses the alternate screen, bracketed paste and the kitty keyboard flags for disambiguation plus alternate keys.
   - It requests no mouse, so your terminal's own text selection keeps working.
   - A **reader goroutine** passes each `pane.screen` event to the program (`Program.Send`).
6. **Drawing (`View`):**
   - Each line's runs become text with SGR styling (`x/ansi`): palette colors stay palette indexes, so your theme applies, and RGB stays RGB. Bubble Tea converts colors down if your terminal has fewer.
   - Control characters are removed from the text first (Security).
   - Lines are joined with newlines. The cursor's position, shape and blink come from the screen, or no cursor when it's hidden.
   - Bubble Tea writes only the changed cells.
7. **Input (`Update`), written to the socket in order from `Update` itself:**
   - A key press becomes `input.key` with code, text, modifiers, and the base and shifted codes (decision 5).
   - A paste becomes `input.paste`.
   - A window-size change becomes `client.resize`.
   - Key releases are ignored.

### When the session ends

1. The shell exits. The server sends `session.closed` (item 009); if that was the last session, the server also shuts down.
2. The client quits Bubble Tea, which restores the terminal: it leaves the alternate screen, restores cooked mode and turns the kitty flags and bracketed paste off. Then it prints `[exited]`, like tmux, and exits 0.

### Error paths

- **Inside a pane without `--force`, or not a terminal:** an error, exit code 1, and nothing is started.
- **The server won't start:**
  - Examples: the socket directory has the wrong permissions, or the socket path is too long.
  - The server writes its startup error to `~/.local/state/gomux/server.log`, even when not in `--foreground` mode.
  - The client sees the server process exit before the socket answers and prints: `the server exited at start-up (exit status 1); see ~/.local/state/gomux/server.log`.
  - If the server stays alive but never answers within 5 s, the client prints the same pointer.
- **Version mismatch:** the existing message, pointing to `gomux kill-server` (item 004).
- **`session.new` refused** (`bad_request`, `failed`, item 009): the server's message, control characters removed, and exit code 1. The terminal is untouched, since Bubble Tea hasn't started yet.
- **The connection drops while attached** (`kill-server` from another terminal, or a server crash): the reader sees EOF, the program quits, the terminal is restored, and the client prints `[server exited]` and exits 1.
- **A panic:**
  - Bubble Tea recovers panics in `Update` and `View` and restores the terminal.
  - The reader goroutine has its own `recover`, which kills the program the same way.
  - CLAUDE.md §6.6 asks for exactly this.
- **Signals:**
  - In raw mode, Ctrl+C and Ctrl+Z are keys and go to the pane.
  - `SIGTERM` quits and restores (Bubble Tea's handler).
  - `SIGHUP` (the terminal was closed) ends the client; the session keeps running.
  - `kill -9` on the client leaves the terminal in raw mode, as with any program. The session is unaffected (CLAUDE.md §8).

### Shutdown and cleanup

- **The client** owns its Bubble Tea program, its reader goroutine (which ends on EOF or when the connection is closed) and the connection.
- **The autostarted server** isn't the client's child for long. A goroutine waits on it, so if it dies early the client reaps it (no zombie). Once the client exits, it is reparented.
- **Server shutdown** is unchanged (item 009).

## What is needed

- **New files:**
  - `internal/client/autostart.go`: start the server, and wait for it or its early exit.
  - `internal/client/ui.go`: the Bubble Tea model, the reader goroutine, and running a session.
  - `internal/client/render.go`: a `proto.Screen` into view content, and the cursor.
  - `internal/client/keys.go`: a Bubble Tea key into a `proto.Key`.
  - Their tests.
- **Changed files:**
  - `cmd/gomux/main.go`: `new`, the usage text, and startup errors written to the log.
  - `internal/proto/proto.go`: `Key` gains `Base` and `Shifted`.
  - `internal/term/keys.go`: uses them.
  - `internal/sock/sock.go`: the lock.
  - `internal/server/session.go`: the longer list of removed variables.
  - `internal/term/pane.go`: holds synchronized frames.
  - `CLAUDE.md`, and brief 011's last box.
- **Types:**

  ```go
  // internal/proto, two optional fields (still protocol 1: older servers ignore them)
  type Key struct {
      Code    rune   `json:"code"`
      Text    string `json:"text,omitempty"`
      Mod     uint16 `json:"mod,omitempty"`
      Shifted rune   `json:"shifted,omitempty"` // the shifted key, e.g. '!' for shift+1 (kitty: alternate keys)
      Base    rune   `json:"base,omitempty"`    // the key on a US layout, e.g. 'c' for the Russian 'с'
  }
  ```

- **Protocol:** no new messages. `Key` grows two optional fields.
- **Config keys:** none. The escape delay and the startup timeout are constants for now (decision 4), since config loading doesn't exist yet.
- **Dependencies:**
  - **`charm.land/bubbletea/v2` v2.1.1,** the client UI chosen by the prototype spike (CLAUDE.md §7, item 002).
  - **What it moves:** ultraviolet from 2026-03-03 to 2026-10-08 and `x/ansi` from v0.11.7 to v0.11.9, both shared with the server's `x/vt`. Also small indirect modules (`muesli/cancelreader` is new; `colorprofile`, `go-colorful`, `go-runewidth`, `xo/terminfo` and `x/sync` move).
  - **Checked in a throwaway worktree:** our whole suite passes, including `TestKeyCodesArePinned` (the key codes on the wire don't move), and `x/vt` v0.1.1's own suite passes with `-race` on the newer ultraviolet and `x/ansi`.
  - **Still to check during implementation:** license and cgo for every module it adds (§13).

## Design

**Decision 1: autostart by re-exec, with `setsid`, the working directory `/`, and early-exit detection.**
- This is CLAUDE.md §6.1's plan, and what tmux (fork plus `setsid`) and herdr (re-exec plus `setsid`) do.
- **The executable is `os.Executable()`,** never a `PATH` lookup, so the client starts exactly the gomux it is.
- **The environment is passed on.** `GOMUX_SOCKET` and the XDG variables must reach the server so it uses the same socket and log. Panes get the creating client's environment through `session.new` anyway.
- **Early-exit detection:** a goroutine waits on the server process, so a server that dies at start-up is reported at once instead of after a 5 s timeout, and is reaped.
- **Rejected:**
  - **A pipe from the server's stderr.** Once the client exits, the server's next write to stderr would kill it with SIGPIPE.
  - **A double re-exec to get rid of the zombie.** The waiting goroutine reaps it already.
- **macOS 27:** whether `setsid` is enough there is Open questions, 1.

**Decision 2: a lock file serializes server start-up** (copied from tmux).
- **The race:** `clearStale` dials an existing socket and removes it on "connection refused". A server that has bound its socket but not yet called `listen` refuses connections too.
  - So two servers starting together can end up with the second deleting the first one's fresh socket and binding its own.
  - The first then runs forever on a socket file that no longer exists: unreachable, and a server with no sessions never exits.
  - Autostart makes this likely: a terminal restoring several tabs that each run `gomux new`.
- **The fix:** `sock.Listen` holds an exclusive `flock` on `<socket>.lock` (0600, opened with `O_NOFOLLOW`) across the stale check, bind and listen.
- **tmux does the same, in the client** (`client_get_lock`): it holds the lock from the failed connect until its forked server has listened.
- **gomux locks in `sock.Listen` instead,** which also covers a server started by hand.
- **Rejected: locking in the client.** gomux's server is a separate process the client can't hand a lock to, as tmux's fork does.

**Decision 3: draw with Bubble Tea's own renderer, from text with SGR styles.**
- `View` returns the screen as styled text built with `x/ansi`, which is already a dependency. Bubble Tea parses it into cells, compares them with the last frame and writes only the difference, inside synchronized output where supported.
- That is the same "redraw only what changed" that tmux's `tty.c` does by hand, with nothing for us to maintain.
- **Cost:** about one parse of 140 KB of text per frame for a busy 200×50 screen. It is measured in this item and recorded; the target is under 2 ms.
- **Rejected:**
  - **Drawing ultraviolet cells directly.** It means writing our own renderer, which is what Bubble Tea is for.
  - **Lipgloss.** There is nothing to lay out until borders and the status bar arrive.
- **Known limit, character widths:**
  - Bubble Tea measures text the way your terminal does: with grapheme widths when the terminal supports mode 2027 (Ghostty does), otherwise with wcwidth. `x/vt` always uses grapheme widths.
  - On a terminal without mode 2027, a line holding something like "❤️" (one column under wcwidth, two under grapheme widths) can shift by a column after it.
  - tmux has the same limit. CLAUDE.md §6.7 already names the protocol fix (start columns on runs) if it ever matters.

**Decision 4: input goes straight from `Update` to the socket, in order. The escape delay is Bubble Tea's.**
- **Writes from `Update`:** `Update` runs on one goroutine, so key, paste and resize events keep their order. A `tea.Cmd` per event would run concurrently and could reorder keys.
  - A write blocks only if the server stops reading. Its reader hands each message to the event loop, which never blocks (item 009).
- **The escape delay:**
  - Bubble Tea waits a fixed 50 ms to tell a lone Escape from the start of an escape sequence (ultraviolet's `DefaultEscTimeout`); no option changes it.
  - On terminals with the kitty keyboard protocol (Ghostty, kitty, WezTerm, iTerm2, foot, recent Alacritty), Escape arrives unambiguously and there is no delay at all. Only legacy terminals, such as Terminal.app, see the 50 ms.
  - CLAUDE.md §6.7 says 25 ms or less. tmux's default is 10 ms (lowered from 500 ms in 3.5), and herdr uses 10 ms with its own input reader.
  - Open questions, 3.
- **Ctrl+C, Ctrl+Z and Ctrl+\\** arrive as keys in raw mode and go to the pane, as in tmux.

**Decision 5: keys carry base and shifted codes** (item 009's review, finding 5).
- The client turns on the kitty protocol's "report alternate keys" and copies `BaseCode` and `ShiftedCode` into `proto.Key`.
- **The server's `legacyKey` uses them:**
  - With Ctrl, a code that has no control code (a Cyrillic letter, say) but a base code that does (a–z and `[\]^_` plus space) uses the base code: Ctrl+С sends `^C`.
  - With Shift, the shifted code gives the text when there is none: Alt+Shift+1 sends `ESC !`.
  - Without the fields (a terminal without the kitty protocol, or an older client), nothing changes.
- The fields are additive, so `proto.Version` stays 1.

**Decision 6: tmux-style exit messages.** `[exited]` when the session's shell exits, and `[server exited]` when the connection drops. They are printed after the terminal is restored, so they stay visible in the normal screen.

**Decision 7: remove more outer-terminal variables from panes.**
- `ITERM_SESSION_ID`, `LC_TERMINAL`, `LC_TERMINAL_VERSION`, `KITTY_WINDOW_ID`, `KITTY_PID`, `WEZTERM_PANE`, `WEZTERM_UNIX_SOCKET`, `WT_SESSION`, `TMUX`, `TMUX_PANE`, `STY`, and `ZELLIJ*`. Added to `replacedVars` in `session.go`.
- **Why:** each one makes programs in a pane think they run directly in that terminal, or inside tmux or zellij, and use features or paths that aren't there. Examples: kitty's image protocol, or a shell integration that talks to WezTerm's socket.
- The list comes from herdr's, checked against what each terminal sets. CLAUDE.md §6.6 says to add variables as they're found.

**Decision 8: the client stays thin, unlike tmux's.**
- **tmux's client** passes its terminal's file descriptor to the server, and the server draws to it with terminfo.
- **gomux's server** sends screens, and the client draws them (CLAUDE.md §6.7, settled by the prototype spike).
- **What that costs:** a screen message per frame instead of terminal bytes.
- **What it buys:**
  - The server never needs to know the client's terminal.
  - Bubble Tea handles the terminal's capabilities (colors, kitty keyboard, synchronized output).
  - Windows and the status bar can later be composed in the client.

**Decision 9: hold a pane's screen while its app draws a synchronized frame** (copied from tmux).
- **The problem:** an app that supports synchronized output (mode 2026; nvim does when the terminal reports it) brackets each redraw with `CSI ?2026h` … `CSI ?2026l`, so the terminal shows it all at once.
  - gomux snapshots on the first byte of output after a pause (item 009), so it would catch nvim's frame half drawn. Your terminal would then show a torn frame for one tick.
- **The fix:** `term.Pane` tracks mode 2026 through `x/vt`'s mode callbacks, like bracketed paste (item 008). While the mode is on, output doesn't signal `Changed`; turning it off signals.
- **`x/vt` must also say it supports the mode.** Apps that ask first, as nvim does, would otherwise never use it.
  - **Measured:** `x/vt` answers the query `CSI ?2026$p` with "not recognized" (`?2026;0$y`) until something sets the mode, and with "reset" (`?2026;2$y`) once it has been.
  - So `StartPane` turns the mode off once before the program starts. A full reset (`ESC c`) forgets it again, and apps rarely ask again after one.
  - Your terminal (Ghostty) supports the mode, so apps see the same answer inside gomux as outside, which keeps with CLAUDE.md §1.
  - A frame left open for more than 1 s signals anyway, tmux's cap, so a crashed app can't freeze its pane.
- **Cost:** a flag and a timer per pane.
- **Not covered:** a screen sent for another reason (attach, resize) can still show an unfinished frame. The next change fixes it.

**Considered, not changed: tmux's exit rule.**
- tmux's server exits when it has no sessions *and* no clients. That would also stop a server whose autostarting client died before creating its session.
- But gomux has no socketpair to the first client: there is a moment between start-up and the first connection with no clients at all. And `gomux ls` against a hand-started server would stop it.
- Such a server is reachable, idle (no timers) and reused by the next `gomux new`, so §6.1 stays as it is.

**How tmux and herdr compare** (sources: tmux master at 7c7a292; herdr at e8d7d97, Rust):

| | tmux | herdr | gomux after this item |
|---|---|---|---|
| Starting the server | fork plus `daemon()`, under `<socket>.lock` | re-exec plus `setsid` (on macOS, through a launchd job) | re-exec plus `setsid`, under `<socket>.lock` |
| Who draws to your terminal | the server, through the client's fd passed with `SCM_RIGHTS` and terminfo | the client (ratatui), from cell diffs | the client (Bubble Tea), from whole screens |
| Emulator | tmux's own | libghostty-vt (Zig, needs cgo) | `x/vt` (pure Go) |
| Input | the server parses your terminal's raw bytes | the client parses; semantic events are re-encoded per pane | the same as herdr |
| Escape delay | 10 ms | 10 ms | 0 with the kitty protocol; 50 ms otherwise |
| Server crash | your terminal stays raw | restored by the client | restored by the client |
| Synchronized frames from apps | held, with a 1 s cap | its emulator handles them | held, with a 1 s cap (decision 9) |

**CLAUDE.md changes:**
- §2 and §9: progress.
- §5: `gomux new` flags, plain `gomux` moving to the sessions item, and the nesting guard comparing the socket.
- §6.1:
  - the autostart details (working directory `/`, early-exit detection, the start-up error in the log);
  - the lock file;
  - the macOS answer from Open questions, 1.
- §6.3: panes hold synchronized frames.
- §6.6: the variable list.
- §6.7: how the client draws, the width limit, and the escape delay.
- §6.8: `Key.Base` and `Key.Shifted`.
- §7: Bubble Tea added, and the ultraviolet and `x/ansi` moves.
- §13: the client strips control characters from screen text, and the lock file.

## Security

- **Screen text is untrusted at the client.**
  - The text in runs comes from pane output. If it ever held a control character, the client would pass it to *your* terminal, which could then act on it: set the title, write the clipboard, or answer a query with bytes that arrive back as typed keys.
  - **Measured:** `x/vt` v0.1.1 already drops C1 controls such as U+009B and U+0085 rather than putting them in cells.
  - **The client still removes C0, DEL and C1 characters from every run,** as CLAUDE.md §13 requires (`client.Printable`'s rule), with a test.
  - Cursor coordinates are clamped to the screen's size.
- **Autostart runs code.**
  - Only the client's own executable (`os.Executable()`), with a fixed argument and no shell.
  - The environment is the user's own, as when they run `gomux server` themselves.
  - `--force` only skips the nesting guard; it never changes what runs.
- **The lock file.**
  - Created 0600 with `O_NOFOLLOW`. In gomux's own directory (0700, checked) nobody else can plant one.
  - In a `GOMUX_SOCKET` directory the user chose, another user could plant a file and stop the server from starting. That denies service but can't hijack anything: the peer-UID check still guards every connection.
- **The socket boundary** is unchanged: peer UID in both directions, frame limits, and the bounded outbox. The two new `Key` fields are runes the server only compares and copies into what the pane receives.
- **Logs:** the server's startup error goes to the log, which holds no environment values or keys. The client logs nothing.
- **`/security-review`** runs before the PR (client output, process spawning, and the socket directory are all touched).

## Test plan

**Unit:**
- **`internal/client/render.go`** (table-driven):
  - runs become the exact styled text, covering every attribute, underline style and kind of color;
  - control characters are removed without shifting the columns;
  - a hidden cursor becomes no cursor, and shapes map one to one;
  - a cursor outside the screen is clamped.
- **`internal/client/keys.go`:** Bubble Tea keys become `proto.Key` with base and shifted codes, and key releases are ignored.
- **The model, with no terminal** (`Update` fed messages, with a fake connection):
  - a screen message updates the view;
  - `session.closed` quits with `[exited]`, and EOF quits with `[server exited]`;
  - a window-size message sends `client.resize`, and keys and pastes are sent in order.
- **`internal/term/keys.go`:** Ctrl+С with base `c` sends `^C`; Alt+Shift+1 with shifted `!` sends `ESC !`; keys without the fields behave as before.
- **`internal/term/pane.go`:**
  - a new pane answers the 2026 query as supported (`?2026;2$y`);
  - output inside `CSI ?2026h` … `CSI ?2026l` signals `Changed` only once the frame closes;
  - a frame left open signals after 1 s;
  - **regression proof:** without the hold, the half frame signals.
- **`internal/sock`:**
  - 20 goroutines call `Listen` on one path: exactly one wins, the rest get `ErrRunning`, and the winner's socket answers.
  - **Regression proof:** without the lock it fails, and the notes record how often.
- **`internal/server`:** the new variables are removed from the pane environment (table-driven, as in item 009).

**End to end** (`cmd/gomux`, the real binary built with `-race`, run **inside a `term.Pane`**: our own PTY and emulator stand in for your terminal):
- **Autostart:** `gomux new` with no server running starts one; the outer screen shows the shell's prompt; typing `echo hi` and Enter shows `hi`.
- **Resize:** resizing the outer pane changes the inner `stty size`.
- **Exit:** `exit` makes the client print `[exited]` and exit 0. The outer emulator is back on the main screen with the cursor visible, and the server and its socket are gone.
- **Nesting:** with `GOMUX` naming the same socket, `gomux new` refuses unless `--force` is given. With another socket, it runs.
- **Concurrent start:** two `gomux new` at once with no server end up with one server and two sessions.
- **A failing start:** the socket directory made unsafe, so the client reports the server's error and the log path within 5 s.
- **`kill-server` while attached:** the client prints `[server exited]`, and the terminal is restored.
- **Real apps,** skipped when not installed: nvim, btop and lazygit start inside `gomux new` and draw (their screens show known text). nvim's `:q` returns to the shell.

**Everything else:**
- `go test -race ./...`, plus `-count=5` and a run under CPU load for the concurrent packages.
- gofmt, vet and staticcheck (darwin and linux), and govulncheck.
- Every commit builds, and test names are compared with `main`.
- **Measured:** the client's View plus render cost for the busy 200×50 screen.

**Manual (you, in Ghostty):** run `gomux new`, then try fish, nvim, btop and lazygit. Resize the window, paste, try Escape in vim, and Ctrl+arrows. Quit the shell and check your terminal is back. On macOS 27, also check Open questions, 1.

## Done when

- [x] `gomux new [name] [-c dir] [--force]` starts the server when needed, creates the session and draws it; typing, pasting and resizing work; exiting restores the terminal
- [x] The start-up race is fixed and startup errors reach the log and the user
- [x] Ctrl on non-Latin layouts and Alt+Shift+digit work (finding 5)
- [ ] nvim, btop and fish are usable in one pane (Phase 2's exit, with you checking by hand). The automated part passes: nvim and btop in `TestAppsRunInsideNew`, fish in the shell matrix. Your check in Ghostty is still to come.
- [x] CLAUDE.md updated (see Design)
- [x] `go test -race ./...` and `govulncheck ./...` pass; `/security-review` and `/code-review` findings fixed or rejected with a reason here
- [x] CI green; merged with Rebase and merge (PR #9)

## Open questions

None left. All three were answered at review on 2026-12-01, as recommended:

1. **macOS 27 and Cmd-Q.**
   - This item ships plain `setsid`.
   - The tmux test is yours to run in Ghostty. If `probe` dies, herdr's `launchctl` workaround becomes its own item right after this one.
   - Meanwhile, CLAUDE.md §6.1 documents the reported workaround (allow the terminal under Background app activity) and the logout limit.
2. **Attach and detach:** in the sessions item, next.
3. **Escape delay:** Bubble Tea's fixed 50 ms is accepted on terminals without the kitty keyboard protocol (no delay with it). CLAUDE.md §6.7 is updated to match.

## Notes after implementation

**Deviations from the design above:**
- **Decision 9 now covers every snapshot,** not just the change signal (code review).
  - When a frame begins, the pane keeps the screen as it was. `Snapshot` returns that copy until the frame ends, so a client attaching or a resize never gets half a frame either. That removes the "not covered" caveat above.
  - The end of a frame signals from the mode callback, so a frame ending and the next one starting in the same read still signals. Before, a pane drawing frames back to back could freeze.
- **The start-up lock** waits at most 10 s (`lockWait`), and refuses a lock file another user owns (code review). The design blocked forever. A lost start-up race is logged at info level, not as an error.
- **A relative `GOMUX_SOCKET` is made absolute** by `config.SocketPath`, and handed to the started server that way (code review). The server runs in `/`, where the relative path meant another file. CLAUDE.md §6.1 is updated.
- **The base-key fallback for Ctrl applies only to non-ASCII keys,** as in kitty (code review). On AZERTY, Ctrl+' had become Ctrl+4, which sends `^\` (SIGQUIT).
- **The environment list is wider than decision 7's.**
  - Added: `VTE_VERSION`, `TERM_SESSION_ID` (Terminal.app and iTerm2), Alacritty's and Konsole's variables, `ITERM_PROFILE`, `WT_PROFILE_ID`, `KITTY_PUBLIC_KEY` and `WEZTERM_EXECUTABLE`.
  - zellij's three variables are listed by name instead of `ZELLIJ*`, so a user's own `ZELLIJ_CONFIG_DIR` stays.
- **Drawing is tested end to end only.** Without a terminal, Bubble Tea knows no window size and draws nothing. So the unit test of `Attach` checks how a session ends, and drawing is checked by the end-to-end tests running the client in a PTY.
- **Two findings from those end-to-end tests** were about the tests, not gomux:
  - **`pendin`:** macOS sets this terminal flag whenever a terminal goes back to line mode, and clears it on the next read. The terminal-settings check ignores it.
  - **The prompt:** macOS's `/etc/bashrc` sets its own, so the tests set a fixed one through `~/.profile` and wait for it before typing, as a user would.
- **Added at your request during this item:**
  - the README's Status section, with a v0.1 checklist, progress bars and a roadmap table;
  - CLAUDE.md §12, step 6: keep it current at each item's close;
  - a `handoff.md` for a documentation agent (kept out of git).

**Measured** (`BenchmarkRender`, a 200×50 screen with a truecolor change every 4 cells):
- Building the styled text takes 0.53 ms (28,521 allocations), and Bubble Tea's parse of it 0.46 ms. That is about 1 ms per frame, under the 2 ms target.
- 100 MB of output through a pane is unchanged from item 011.

**Regression proofs** (each test run against the code without the change):
- **The start-up lock:**
  - Without it, `Listen` deleted a starting server's socket (`TestListenWaitsForAServerStartingUp`), and `TestConcurrentListenHasOneWinner` failed 30 runs out of 30.
  - `TestLockGivesUpOnAHeldLock` caught the wait that never ended.
- **Startup errors:** `TestServerStartErrorsReachTheLog` found an empty log. `TestALosingServerLogsNoError` found an ERROR line.
- **Synchronized frames:**
  - The three tests failed without the hold: the query answered `0`, a half frame signaled, and an open frame signaled before the cap.
  - Without the review fix, the back-to-back and mid-frame tests failed.
- **Keys:** Ctrl+С typed "с", Alt+Shift+1 sent `ESC 1`, and AZERTY's Ctrl+' sent `\x1c`.
- **The environment:** `TestPaneEnvDropsOuterTerminalIdentity` listed every variable that reached the pane.
- **A relative socket:** the `config` test got a relative path, and the autostart test saw the server exit at start-up.

**Checks run:**
- `go test -race ./...`, plus `-count=5` of `internal/term`, `internal/server`, `internal/client` and `internal/sock`, and three runs under CPU load (12 × `yes`) that also included `cmd/gomux`.
- The shell matrix with sh, dash, bash, zsh and fish.
- gofmt, `go vet` and staticcheck for darwin and linux, govulncheck, `go mod verify`, and a cgo-free linux build.
- New modules checked: MIT or BSD, and no cgo.
- Every commit builds and passes on its own.
- Test names compared with `main`: 183 before, 233 after, none removed.
- **Not tested:** refusing another user's lock file, which needs a second account.

**`/security-review`:** no findings.
- **Screen text** reaches your terminal only through `client.Printable`, and styles and the cursor only as parsed numbers.
- **Pane output** gains no way to type into the shell.
- **Autostart** uses `os.Executable()`, with no `PATH` lookup and no shell, and every connection goes through the peer-UID check.
- **The lock file** is safe in gomux's own directory.
- **Nothing new is logged** about the environment, keys or screens.

**`/code-review`** (high): no design problems; 7 findings, all fixed.
1. A relative `GOMUX_SOCKET` broke autostart.
2. Back-to-back synchronized frames could freeze a pane.
3. AZERTY's Ctrl+punctuation sent control codes.
4. The start-up lock could wait forever.
5. A lost start-up race was logged as an error.
6. A resize mid-frame sent a torn frame (fixed by 2).
7. Two test helpers duplicated each other.

**Still yours to do:**
- **The Cmd-Q test on macOS 27** (Open questions, 1).
- **Using it by hand in Ghostty:** fish, nvim, btop and lazygit; resize, paste, Escape in vim, and Ctrl+arrows.
