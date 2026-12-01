# 009 — Sessions in the server

Status: Done
Phase: 2 (CLAUDE.md §9)
Branch: `feat/009-server-sessions`. Feature work, so it gets a PR (CLAUDE.md §14); this brief is the PR's first commit.
Issue: none

Approved 2026-11-26 ("continue", in reply to the request for approval), with the decisions in Open questions.

## What it does

The server can now run sessions. A client asks for a new session (`session.new`), giving a name, a directory, its terminal size and its environment. The server starts the user's shell there as a login shell, in a pane (item 008's `term.Pane`), and the connection that asked becomes **attached** to the session:
- **the server streams the pane's screen** to it: the whole screen at once, then again each time it changes, at most about 60 times a second;
- **the client sends input** as events: key presses, pastes, and its new size when the terminal is resized.

When the shell exits, its session ends and attached clients are told. When the last session ends, the server exits (open decision 2 in CLAUDE.md §11, which assumed yes). `kill-server` now kills every pane before it returns. `gomux ls` lists the sessions, each with its creation time and whether a client is attached.

**This is half of the planned `gomux new` item, split in two** (Open questions, 1). Nothing draws a screen yet. Item 010, `gomux new`, adds the client that draws the pane and starts the server automatically. Until then the server is started by hand and tested over the protocol.

**Out of scope:**
- **Drawing, autostart, and the `gomux new` command:** item 010.
- **`attach`, `detach`, `kill`, `rename`,** the detach key and the nested-session guard: the sessions item (Phase 3). The guard belongs to the `new` and `attach` commands, so it comes with item 010.
- **Windows and splits:** a session has exactly one pane until the windows-and-panes item (Phase 4). No `Window` type is added before then (CLAUDE.md §4: no placeholders).
- **Mouse events:** moved to the windows-and-panes item (Open questions, 2).
- **The terminal's default colors** (the two limits in CLAUDE.md §6.6): their own small item after 010 (Open questions, 3).
- **`general.shell` from the config file:** there is no config loading yet. The shell comes from `$SHELL` (Design).
- **Sending only changed lines:** full screens for now (Design, decision 3).

## Concepts

- **Attached client.** A connection that receives a session's screen and sends it input. In tmux terms, a client attached to a session. Here the connection that created a session is attached to it until the session ends or the connection closes. A connection that only asks questions (`gomux ls`) is not attached.
- **Requests and events.** A request carries a `request_id` and gets exactly one reply with the same ID (CLAUDE.md §6.8). An event carries no ID and gets no reply. Screens go from server to client as events; keys, pastes and resizes go from client to server as events. Replying to each key would double the traffic and add nothing: there is nothing useful to say back.
- **Coalescing ("latest wins").** A screen update replaces any update still waiting to be sent, because only the newest screen matters. A client that reads slowly therefore never has a growing backlog: it skips intermediate screens and gets the newest one. CLAUDE.md §6.3 requires this.
- **Rate limit (leading edge).** A pane that changes gets its new screen sent right away, then nothing more for 1/60 s. Changes during that pause are merged into one update sent when it ends. Typing echoes immediately, and `cat bigfile` costs at most 60 screens a second. No timer runs while nothing changes, which keeps an idle server at about 0% CPU (CLAUDE.md §8).
- **Back-pressure.** What happens when a receiver is slower than a sender. Here each client has a small bounded outbox. Screens can't fill it (at most one is ever waiting, see coalescing). If replies and other events fill it, the client has stopped reading, and the server disconnects it rather than wait. The event loop never blocks on a client.
- **Login shell and inherited environment.** Started as `-zsh`, a shell reads the login profile, which sets up PATH on macOS. The pane gets the environment of the client that created the session (its PATH, virtualenv, locale), not the server's, which may be days old (CLAUDE.md §6.6). Read more: `man bash`, section INVOCATION.

## Flows

```
  client connection             server                                   one pane
  ─────────────────             ──────                                   ────────
  reader goroutine ──messages──▶ event loop ── SendKey/Paste/Resize ───▶ term.Pane
                                   │  ▲                                     │
                                   │  └──── changed, exited ──── forwarder goroutine
                                   │                              (≤ 60 changes/s)
                                   ▼
  writer goroutine ◀── outbox: ordered, ≤ 64 messages, ≤ 1 screen waiting
        │  takes the snapshot when it sends ────────────────────────▶ Snapshot()
        ▼
     socket
```

### Happy path: a new session

1. **Client:** connects and says hello (unchanged), then sends a `session.new` request: name (may be empty), an absolute directory, cols and rows, and its environment.
2. **Connection reader goroutine:** passes the request to the event loop.
3. **Event loop:**
   1. Checks the request (Error paths). An empty name becomes the lowest unused number: `0`, `1`, …, as in tmux. The size is clamped to 1–1000 columns and 1–500 rows (Security).
   2. Picks the shell: `$SHELL` from the client's environment if it's an absolute path to an executable file, otherwise `/bin/sh`, as tmux does.
   3. Builds the pane's environment from the client's (Design, decision 4).
   4. Starts the shell with `term.StartPane`: argv[0] is `-` plus the shell's base name, the working directory is the requested one. Starting a process takes milliseconds and waits on nothing else, so it runs in the loop.
   5. Records the session (ID, name, creation time, the pane, its attached clients), starts the pane's **forwarder goroutine**, attaches the connection, and queues the reply (`{"name": …}`) and then the first screen in the connection's outbox, in that order.
4. **Connection writer goroutine:** sends the outbox in order. For a screen it takes a fresh `Snapshot()` at that moment and sends it as a `pane.screen` event.
5. **The shell prints its prompt.** Item 008's reader writes it into the emulator, which now also signals "changed" (Design, decision 2). The forwarder passes that to the loop, and the loop queues a screen for every client attached to the session, unless one is already waiting.

### Input

- **`input.key`** `{code, text, mod}` → the loop → `pane.SendKey`. The emulator encodes it for the program's modes (item 008).
  - **Why keys need normalizing first.** Bubble Tea turns on key disambiguation in your terminal, so it reports combinations such as Shift+Enter and Ctrl+Shift+A as distinct keys. `x/vt` encodes keys the legacy way only, and has no encoding for those: it would send nothing, so Shift+Enter would do nothing in a shell.
  - **The rule:** reduce each key to what a legacy terminal sends for it.
    - Lock-key modifiers (Caps Lock, Num Lock) and the repeat flag are dropped.
    - Shift is dropped while Ctrl is held: Ctrl+Shift+A sends Ctrl+A.
    - Shift and Ctrl are dropped on Enter, Tab, Backspace and Escape, except Shift+Tab. Ctrl+Backspace sends Ctrl+H, as most terminals do.
  - The exact list is settled by a test that sends every common key with every Shift/Ctrl/Alt combination and requires each to produce bytes (Test plan).
- **`input.paste`** `{text}` → `pane.Paste` (item 008: sanitized, bracketed if the program asked for it, accepted or refused whole). A refused paste is dropped. There is nothing to show yet, so it is logged at debug level, without the text.
- **`client.resize`** `{cols, rows}` → clamped like the creation size → `pane.Resize`. The program gets SIGWINCH and redraws, and the new screen follows through the normal path.
- **Events from a connection that isn't attached, and unknown events,** are ignored with a debug log. Unknown *requests* still get an `unknown_type` error reply, as today.

### Error paths

- **A bad `session.new`** gets an error reply, and nothing is left behind (no session, no process):
  - `bad_request`: the payload doesn't decode; the name has control characters or is over 256 bytes; the directory isn't absolute.
  - `failed`: the name is taken; the shell won't start (for example, the directory doesn't exist). The message gives the reason.
- **A client stops reading** (its process is stopped with ctrl-z, say): its screens coalesce, so its outbox only fills if 64 replies or events pile up. Then the loop disconnects it. Its session keeps running, and other clients and panes are unaffected. A test proves this.
- **A client disconnects** (killed, terminal closed): the reader sees the connection close and tells the loop, which detaches it. **The session keeps running**, with no client, and shows in `gomux ls`. Reattaching comes with the sessions item; until then `kill-server` ends it.
- **A pane's program stops reading its input:** keys and pastes are dropped once its queue is full (item 008). Nothing else waits.

### Session end

1. The shell exits. The forwarder sees `Done()` and tells the loop.
2. **Event loop:** removes the session, and queues a `session.closed` event for each attached client. It goes after any screen already waiting, so a client can still show the final screen.
3. If that was the last session, the loop starts the server's shutdown (below), as if `kill-server` had been sent.
- **Known race:** a `gomux new` that connects just as the last session ends can find the server shutting down. Its connection then closes before the reply. Item 010's client reports that and suggests running the command again.

### Shutdown and cleanup

Triggered by `kill-server`, SIGTERM or SIGINT, or the last session ending:
1. The listener closes, which removes the socket file. No new connections.
2. **The event loop** kills every pane in parallel (`Kill`: SIGHUP to the process group, SIGKILL after 2 s, CLAUDE.md §6.6) and waits for all of them. Then it closes every client's outbox. Forwarders stop, because they also watch the server's context.
3. **Each connection** gets 1 s to flush its outbox (the `kill-server` reply, a `session.closed`), then is closed.
4. `Serve` returns once every goroutine has finished.

So when `gomux kill-server` returns, every pane's process group has been killed. Today it returns as soon as the socket is gone, because there are no panes.

## What is needed

- **Changed files:**
  - `internal/proto/proto.go`: the new types and constants.
  - `internal/term/pane.go`: the change signal; `SendKey` takes a `proto.Key` and normalizes it.
  - `internal/server/server.go`: the loop and connection handling, reworked for attached clients and events.
  - `cmd/gomux/main.go`: `ls` prints the new fields.
  - Their tests, and `CLAUDE.md`.
- **New files:**
  - `internal/server/session.go`: the session, naming, the shell choice and the pane environment.
  - `internal/server/client.go`: an attached connection: its outbox and writer goroutine.
  - `internal/server/session_test.go`.
- **Types and functions:**

  ```go
  // internal/proto
  type SessionNew struct {            // payload of a session.new request
      Name       string   `json:"name,omitempty"` // empty: the server picks one
      Dir        string   `json:"dir"`            // absolute
      Cols, Rows int      // json "cols", "rows"
      Env        []string `json:"env"`            // the client's environment
  }
  type SessionNewReply struct { Name string `json:"name"` }
  type SessionInfo struct {           // gains two fields
      Name     string    `json:"name"`
      Created  time.Time `json:"created"`
      Attached int       `json:"attached"` // clients attached
  }
  type Key struct {                   // payload of input.key
      Code rune   `json:"code"`           // ultraviolet's key codes (Design, decision 5)
      Text string `json:"text,omitempty"`
      Mod  uint16 `json:"mod,omitempty"`  // ultraviolet's modifier bits
  }
  type Paste struct { Text string `json:"text"` }  // payload of input.paste
  type Size struct { Cols, Rows int }             // payload of client.resize

  // internal/term
  func (p *Pane) SendKey(k proto.Key)           // was vt.KeyPressEvent
  func (p *Pane) Changed() <-chan struct{}       // receives after the screen may have changed
  ```

- **Protocol messages** (`proto.Version` stays 1: everything is new or an added field):

  | Type | Kind | Payload |
  |---|---|---|
  | `session.new` | request → reply | `SessionNew` → `SessionNewReply`; the connection is then attached |
  | `pane.screen` | event, server → client | `Screen` (item 008) |
  | `session.closed` | event, server → client | none: the attached session ended |
  | `input.key` | event, client → server | `Key` |
  | `input.paste` | event, client → server | `Paste` |
  | `client.resize` | event, client → server | `Size` |

  New error codes: `bad_request` and `failed` (Error paths).
- **Config keys:** none.
- **Dependencies:** none.

## Design

**Decision 1: the event loop owns sessions; goroutines around it never touch them.** This is CLAUDE.md §6.3's model, now with real state.
- **The loop owns** the session list, which clients are attached where, and each pane's place in a session.
- **Per pane, a forwarder goroutine** waits on the pane's change signal and on `Done()`, and passes both to the loop. Waiting on many panes from the loop itself would need `reflect.Select`; one small goroutine per pane is the usual Go answer.
- **Per connection, a reader goroutine** (today's connection goroutine) passes requests and events to the loop, and a **new writer goroutine** sends the outbox.
- **The loop never blocks on a client:** it only queues into outboxes without blocking. Its calls into a pane are short and never wait on the program: `SendKey` and `Paste` queue into the `Term` without blocking (item 008), and `Resize` is one `ioctl`. `Kill`, which can take seconds, runs only at shutdown, when the loop has nothing else to do.

**Decision 2: the pane signals changes; the forwarder rate-limits; the writer takes the snapshot.**
- **`term.Pane.Changed()`** is a channel with room for one signal. After output reaches the emulator, and after a resize, the pane sends without blocking. If a signal is already waiting it is dropped, because one means "look again". This is the "dirty" notification item 008 left out.
- **The forwarder** passes a change to the loop, then sleeps 1/60 s before passing the next. Changes during the sleep collapse into the one waiting signal. That's the whole render tick: one line, and nothing runs while a pane is idle.
- **The loop** queues a *screen marker* (a reference to the pane), not a snapshot, for each attached client, and only if that client has no marker waiting yet (an atomic flag the writer clears).
- **The writer** clears the flag, then takes the snapshot when it gets to the marker. So the snapshot is as fresh as possible, and a change after the flag is cleared queues a new marker, so no change is ever lost. Snapshots are taken in the writers, off the loop, and each client is held back only by its own speed.
- **Rejected: snapshot in the loop, latest-wins slot per client.** A separate slot isn't ordered with the outbox, so a screen could overtake the `session.new` reply, or come after `session.closed`.

**Decision 3: full screens, not changed lines** (`shortcut:`). CLAUDE.md §6.7 plans per-line updates. Full screens are simpler and correct with coalescing, because there's no previous state to keep consistent. A busy 200×50 screen is a few tens of KB of JSON, sent at most 60 times a second over a local socket. The test plan measures it. CLAUDE.md §6.7 and the §6.8 shortcut note change to say this. Changed lines are a contained later change: each writer already knows the last screen it sent.

**Decision 4: the pane's environment** (CLAUDE.md §6.6, as specified there):
- Start from the client's environment.
- Remove the variables that describe the outer terminal: `TERM_PROGRAM_VERSION`, `TERMINFO`, `GHOSTTY_*`.
- Set `TERM=xterm-256color`, `COLORTERM=truecolor`, `TERM_PROGRAM=gomux`, `GOMUX=<socket path>` and `GOMUX_PANE=<pane ID>`, replacing any the client had.
- Pane and session IDs count up from 1 per server and are never reused (CLAUDE.md §6.4).

**Decision 5: keys travel with ultraviolet's numeric codes.** Bubble Tea v2's keys and `x/vt`'s are both ultraviolet's `Key`, so the client copies three fields and the server copies them back.
- **The risk:** ultraviolet numbers its special keys with `iota`. An upgrade that inserts a key would shift every later code, and two gomux builds with different library versions would misread each other's keys.
- **The guard:** a test pins the modifier bits and the first and last special-key codes. An upgrade that moves them fails the test, and that change then needs a protocol version bump.
- **Rejected:** gomux's own names for about 150 keys and a mapping table both ways. That's a lot of code for a risk a test catches.

**Decision 6: the size cap** (CLAUDE.md §13, owed since item 008). Client sizes are clamped to 1–1000 columns and 1–500 rows before they reach an emulator. Measured: an `x/vt` emulator takes about 5 MB at 80×24, 27 MB at 500×200 and 119 MB at 1000×500. A 4K screen at a small font is about 550×150. The PTY allows up to 65535×65535, which would be several hundred GB.

**Found while measuring, for Phase 5:** `x/vt` keeps scrollback as full rows of 112-byte cells, so a wide pane full of scrollback can take hundreds of MB (10,000 lines × 240 columns ≈ 270 MB). It's bounded, as CLAUDE.md §8 asks, but large. Recorded in CLAUDE.md §9 under Phase 5 (scrollback), not fixed here.

**CLAUDE.md changes:**
- §2 and §9: current state and Phase 2 progress, with the split into items 009 and 010.
- §6.1: the server exits when its last session ends.
- §6.3: the forwarder, the outbox and writer, and the leading-edge rate limit replacing "render tick".
- §6.4: a session holds one pane until windows exist.
- §6.6: the shell fallback and the environment as built.
- §6.7 and §6.8: full screens for now, the new messages, and keys as ultraviolet codes.
- §11: open decision 2 resolved.
- §13: the size cap is in place.

## Security

**The socket** (CLAUDE.md §13). Only same-user processes get this far (peer check, item 004), but their input is still checked, so a bug or a hostile process can't crash the server or exhaust its memory:
- **Sizes** are clamped (decision 6).
- **Names** are checked for control characters and length. They are printed by `ls` and, later, in the status bar.
- **The directory** must be absolute. It is used only as the shell's working directory.
- **Payloads** that don't decode get `bad_request`.
- **Memory per client is bounded:** at most one screen waiting, and at most 64 other messages, then a disconnect. **Input** is bounded by item 008's 1 MiB input queue and the 16 MiB frame limit.

**Running the user's shell with the client's environment.** The client runs as the same user, so the shell path and environment it sends (including `LD_PRELOAD` and the like) carry no more authority than the user already has. This is the same as typing the command yourself. The server never builds a shell command string: the shell is started directly with fixed arguments.

**Pane output** reaches clients only as snapshot text, which the emulator has already stripped of control sequences. Item 010's client strips control characters again before drawing (CLAUDE.md §13).

**Logs:** session start (name, shell path, PID) and end (exit status), as CLAUDE.md §6.13 allows. Never the environment, keys, pastes or screens. Input events are logged only by type, at debug level, as requests are today.

**Signals:** unchanged. Panes are killed only through `term.Pane.Kill`, with item 006's process-group rules.

`/security-review` runs before the PR, since this item touches the socket boundary.

## Test plan

**Server** (`session_test.go`, over the real socket and protocol, with `/bin/sh` as `$SHELL` in the request env, per CLAUDE.md §15):
- **A session runs a shell:** `session.new` gets a reply, then a screen with a prompt. Typing `echo AB""CD` and Enter as key events produces a screen line reading `ABCD`.
- **The pane's environment:** the client's own variable gets through. `TERM`, `COLORTERM`, `TERM_PROGRAM`, `GOMUX` and `GOMUX_PANE` have gomux's values. `TERM_PROGRAM_VERSION`, `TERMINFO` and a `GHOSTTY_*` variable are gone. Checked with `printf`, table-driven.
- **The shell choice:** `$SHELL` unset, relative, or not executable all give `/bin/sh`. `$0` shows `-sh` (a login shell).
- **`session.new` errors,** table-driven: an undecodable payload, a name with control characters, a name over 256 bytes, a relative directory, a missing directory, a taken name. Afterwards `session.list` is unchanged, and no process is left.
- **Default names** are `0`, `1`, and `0` again after session `0` ends.
- **Sizes are clamped:** creating at 100000×0 gives a 1000×1 screen; a resize event is clamped the same way.
- **Resize:** a `client.resize` event, then `stty size` prints the new size.
- **Paste:** an `input.paste` event reaches the program.
- **Events before attaching, and unknown events,** are ignored: the connection stays usable.
- **Rate limit:** a pane printing nonstop for 1 s produces at most about 60 screens to a reading client. The test counts them over a fixed window, which is an observation window (CLAUDE.md §15).
- **A slow client can't hurt anyone:** client A attaches and stops reading while its pane floods output. Client B's `session.list` still answers promptly, and A's pane keeps running.
- **A disconnect keeps the session:** an attached client closes its connection; the session is still listed, with 0 attached.
- **Session end:** `exit` produces `session.closed`, and the session is gone from `session.list`. With a second session still running, the server stays up. When the last one ends, the server exits and its socket is gone.
- **`kill-server` kills panes:** with two sessions, once `server.kill`'s connection closes, both panes' process groups are gone (`kill(-pgid, 0)` returns ESRCH).
- **Existing server tests** (handshake, version mismatch, timeouts, concurrent clients) keep passing; the list of test names is compared before and after (CLAUDE.md §15).

**Pane** (`pane_test.go`):
- **`Changed()`** fires after output and after a resize.
- **Every key combination produces bytes:** letters, digits, punctuation, Space, Enter, Tab, Backspace, Escape, the arrows, Home/End/Page Up/Page Down/Insert/Delete and F1–F12, each with every combination of Shift, Ctrl and Alt, into an emulator with no PTY.
- **Normalization gives the legacy bytes,** table-driven: Shift+Enter and Ctrl+Enter send `0d`; Ctrl+Shift+A sends `01`; Ctrl+Backspace sends `08`; Shift+Tab still sends `1b 5b 5a`; a key with Num Lock set encodes as without it.
- **Key codes are pinned** (decision 5).
- The existing pane and shell-matrix tests switch to `proto.Key` and keep passing.

**End to end** (`cmd/gomux`): with a server started by hand and a session created over the protocol, `gomux ls` prints the session's name, its creation time and "(attached)".

**Everything else:**
- `go test -race -count=5 ./internal/server ./internal/term`, and again under CPU load (CLAUDE.md §15).
- gofmt, `go vet` (darwin and linux), staticcheck and govulncheck are clean.
- **Measured:** the JSON size of a full screen of busy output (btop-like colors at 200×50), recorded in the notes (decision 3).
- **Manual:** none. Item 010 is the first thing you can open.

## Done when

- [x] `session.new` starts the user's login shell with the client's environment, attached to the asking connection
- [x] Screens stream with coalescing and at most about 60 updates per second; keys, pastes and resizes reach the pane
- [x] Sessions end with their shell; the server exits after the last one; `kill-server` kills every pane before returning
- [x] `gomux ls` shows the creation time and attachment
- [x] CLAUDE.md updated (see Design)
- [x] `go test -race ./...` and `govulncheck ./...` pass; the race tests also pass under load
- [x] `/security-review` and `/code-review` findings fixed or rejected with a reason here
- [x] CI green; merged with Rebase and merge (PR #6)

## Open questions

None left. All four were answered at review on 2026-11-26, each as recommended:

1. **Split the `gomux new` item in two?** Yes. This item is the server side. Item 010 adds autostart, `gomux new` with its nesting guard, and the client that draws the pane and sends input. Together they would be one of the largest PRs so far; each half can be reviewed in one sitting, and the protocol is a clean seam between them.
2. **Mouse: move it to the windows-and-panes item?** Yes. To forward the mouse, the client must capture it, which turns off your terminal's own text selection. With one pane and no copy mode, the only gain would be clicks in apps such as btop. The windows-and-panes item needs the mouse anyway, for focus and wheel scrolling. Until then, your terminal's selection keeps working. In vim and less, most terminals turn the wheel into arrow keys on the alternate screen.
3. **Terminal default colors: their own item after 010?** Yes. Both limits in CLAUDE.md §6.6 need the client to ask your terminal for its colors, and need a protocol field. Neither blocks Phase 2's goal ("nvim, btop and fish usable"). The visible effect until then: in a light-background terminal, apps that ask pick dark-theme colors.
4. **Should the server exit when its last session ends?** Yes, like tmux. This resolves open decision 2 in CLAUDE.md §11. Otherwise an idle server would stay running after your last shell exited, until `kill-server`.

## Notes after implementation

**Deviations from the design above:**
- **Keys needed more than normalizing.** The exhaustive key test (Test plan) showed that `x/vt` v0.1.0 has no encoding at all for modified arrow, Home/End, Insert/Delete, Page Up/Down and function keys. Ctrl+Left, for example, typed nothing. Without the new code, 143 of the 608 combinations tested typed nothing.
  - The pane now sends those keys itself, in xterm's form (`CSI 1;m X` and `CSI n;m ~`). Ctrl with digits and `/` gets xterm's control codes (Ctrl+/ sends `0x1f`); other Ctrl combinations with no control code send the plain key.
  - This lives in its own file, `internal/term/keys.go`, rather than in `pane.go`.
- **`screenText` moved to `testutil.ScreenText`.** The server tests needed it too, and CLAUDE.md §15 says to move a shared helper rather than copy it.
- **The event loop closes the listener as the first step of its shutdown.** The design had a separate goroutine close it when the context ended. A verbose test run caught `TestCancelShutsDown` failing intermittently: a writer could close its connection before that goroutine had removed the socket file, so a client could see the connection close while the socket still existed. With the loop doing both, the order is fixed: socket removed, panes killed, outboxes flushed and closed. The test then passed 30 times out of 30.
- **The writer skips a message over the frame limit** instead of dropping the connection. `proto.Write` checks the size before writing anything, so the stream stays intact. Only pathological output (huge grapheme clusters) can produce such a screen. `TestOversizedMessageIsSkipped` covers it.
- **A pane's `SHELL` names the shell it runs** (code review, finding 6). When the client's `$SHELL` was rejected, the pane used to keep it, so programs that start `$SHELL` (vim's `:sh`) tried the bad one. tmux does the same. Recorded in CLAUDE.md §6.6.
- **Sessions have no ID.** Nothing refers to sessions by ID yet, so there is no field. Panes have IDs (for `GOMUX_PANE`), counted from 1 per server.

**Measured** (decision 3), at 200×50:
- A screen with a truecolor foreground and background change every 4 cells is 156 KB of JSON and takes 2.2 ms to snapshot and encode.
- With a change in every cell, it is 537 KB and 3.2 ms.
- The brief guessed "a few tens of KB"; that was wrong for colorful screens. At the 60-per-second cap, a pane redrawing such a screen nonstop costs about 13–19% of a core per client.
- Decision 3 still stands. The common flood is scrolling output, which changes every line, so changed lines wouldn't help. If profiles show the cost, the fix is CLAUDE.md §6.8's binary frame. The numbers are recorded in §6.7.

**Regression proofs** (each test run against code with the behavior removed):
- Without the key normalization, `TestEveryKeyCombinationTypesSomething` reports 143 combinations that type nothing, and 16 cases of `TestKeysTypeWhatXtermSends` fail.
- Without the change signal on resize, `TestChangedSignalsOutputAndResize` fails.
- Without the forwarder's pause, `TestScreensAreRateLimited` counts 227 screens in one second.

**Checks run:**
- `go test -race -count=5 ./internal/server ./internal/term`, both normally and under CPU load (12 × `yes`).
- The full suite with `-race`.
- gofmt, `go vet` and staticcheck for darwin and linux, and govulncheck.
- Test names before and after: none removed, 25 added (3 of them from the code review).

**`/security-review`:** no findings.
- It checked that the peer-UID check and handshake still come before any session request.
- It checked that the shell is started without a shell string, that pane output has no new path into a shell's input, that `ls` strips control characters, and that nothing logs keys, pastes or environment values.
- Informational only: "session started" logs the shell's path. CLAUDE.md §6.13 allows logging a pane's command at spawn.
- Carried forward to the `gomux new` item: the client must strip control characters from screen text before drawing it (CLAUDE.md §13).

**`/code-review`** (high): 8 findings. Six were fixed, one rejected and one deferred. Each fix's test failed on the old code.
1. **Keys x/vt doesn't know typed U+FFFD:** F13 and above, numpad navigation keys with Num Lock off, Menu, Print Screen and others. x/vt's fallback types `string(code)`, which is U+FFFD for codes outside Unicode. Fixed in `keys.go`: numpad navigation keys are sent as the keys they stand for, and keys legacy terminals don't have send nothing. Tests: `TestKeysLegacyTerminalsLackTypeNothing`, plus numpad keys in the exhaustive test, which now also rejects U+FFFD.
2. **Rejected:** "the event loop can still handle a request after `stop()`, because `select` picks at random among ready cases." It can't happen.
   - Every send to the loop is a `select` that also waits on `ctx.Done()`, and `stop()` closes that channel, which wakes every sender already waiting.
   - From then on the loop always has a ready case, so it never waits either. A handoff on an unbuffered channel needs one side waiting, so none can happen.
   - Two tests built to line up the race never caught it on the old code in 1,800 rounds: one pipelined `server.kill` and `session.new` on one connection; the other queued them on separate connections while the loop forked a shell, and checked the log's order. The check and the test were dropped rather than kept for a bug that doesn't exist.
3. **A connection that finished its handshake during shutdown closed while the panes were still alive.** It couldn't be registered any more, so it took an early return that skipped the shutdown order. Fixed: during shutdown, such a connection closes only after the loop has finished. Test: `TestLateConnectionClosesOnlyAfterPanesDie`.
4. **A second `session.new` on one connection could skip the new session's first screen.** The "screen waiting" flag is per client, and the waiting marker could be the previous session's. Fixed: attaching always queues the new session's screen. Test: `TestSwitchingSessionsQueuesTheNewScreen`.
5. **Deferred to the `gomux new` item:** Ctrl with a non-Latin layout (Ctrl+С types "с"), and Alt+Shift+1 sending `ESC 1` rather than `ESC !`. `proto.Key` carries no base or shifted key, so the server can't know them. Bubble Tea reports them only when the client asks the terminal for alternate keys. The client item checks what it reports and can add the two fields, which is an additive protocol change.
6. **The pane kept a rejected `$SHELL`.** Fixed (see deviations). `TestShellChoice` now checks `$SHELL` too.
7. **The new `Changed` test sat between another test and its doc comment.** Moved.
8. **A fixed sleep in `TestSlowClientHurtsNoOne` wasn't marked as an observation window** (CLAUDE.md §15). It is now.
