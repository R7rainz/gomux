# 014 — A lighter client: ultraviolet instead of Bubble Tea

Status: Done
Phase: 2 (CLAUDE.md §9)
Branch: `refactor/014-light-client`. It changes code, so it gets a PR (CLAUDE.md §14); this brief is the PR's first commit.
Issue: none

Approved 2026-12-02 ("014 approved, go ahead with it"), with the recommended answers to both open questions.

## What it does

The client that `gomux new` runs, which draws your pane, uses **about half the memory and nothing at all while idle**. Escape also reaches vim faster on terminals without the kitty keyboard protocol.

Measured on a busy 200×50 screen redrawn 60 times a second (Design, decision 1):

| | Memory | Idle CPU | Escape delay without the kitty protocol |
|---|---|---|---|
| Today (Bubble Tea) | 20.0 MB (16.5 MB in real use with btop) | about 5 ms a second: it redraws on a 60 fps timer even when nothing changed | 50 ms, fixed |
| After (ultraviolet directly) | about 10–11 MB | none: it draws only when a new screen arrives | 10 ms, like tmux |
| For reference | a bare Go program: 4.2 MB; tmux's server (C): 4.1 MB | | |

Nothing changes in what you see or type. The end-to-end tests of item 012 are the contract and keep passing unchanged.

**Out of scope:**
- **The server's memory.** 13–20 MB with one pane. Most of it is the emulator, which the windows-and-panes item measures per pane, once there are several.
- **Our own renderer with compact cells,** like tmux's. It's the smallest possible, but it means a lot of terminal-handling code (decision 4).
- **Lipgloss,** for gomux's own chrome (borders, status bar): decided when that arrives (decision 5).

## Concepts

- **Bubble Tea and ultraviolet.**
  - Bubble Tea is a framework: it runs a model, an update loop and a view. Its view is a *string* with style escape codes, which it parses back into cells every frame, compares with the last frame, and writes the differences.
  - **ultraviolet** is the library underneath Bubble Tea. It does the terminal work: raw mode, input decoding, a grid of cells, and the diffing renderer. Our server's emulator (`x/vt`) already uses it, so it is already in the binary.
  - Using it directly skips the string round trip, and Bubble Tea's 60 fps render timer.
- **Where a Go program's memory goes.** Go's runtime alone costs about 4 MB. On top come the live data, here two cell grids (the frame drawn and the frame before), plus *garbage*: data from earlier frames that the collector hasn't freed yet.
  - Go lets the heap grow to twice the live data before collecting (`GOGC=100`). Lowering it to 50 frees garbage sooner, for a little more CPU, and still scales with the screen size.
  - Read more: `go doc runtime/debug.SetGCPercent`.
- **The escape delay.** A terminal sends Escape as the byte ESC, which is also how arrow keys and Alt+key combinations start. A reader waits briefly to see whether more bytes follow.
  - With the kitty keyboard protocol (Ghostty, kitty, WezTerm, iTerm2, foot) there is nothing to wait for.
  - Without it (Terminal.app, tmux), the wait is the delay. Bubble Tea fixes it at 50 ms; tmux uses 10 ms.

## Flows

The flows of item 012 don't change. Inside the client:

1. **Starting** (`Conn.Attach`):
   - An ultraviolet `Terminal` starts on the user's terminal: raw mode, the alternate screen, and bracketed paste.
   - It sets the kitty keyboard flags (disambiguation, alternate keys) and an escape timeout of 10 ms.
   - It detects the terminal's color depth (`colorprofile`), as Bubble Tea did.
   - It asks whether the terminal supports synchronized output (mode 2026) and turns it on if so. Grapheme widths (mode 2027) are negotiated by ultraviolet itself.
2. **One event loop** (the attach goroutine) waits on three things:
   - **terminal events:** keys, pastes and size changes, sent to the server in order, as today;
   - **server events** from the existing reader goroutine: a new screen, `session.closed`, or the connection dropping;
   - **SIGTERM and SIGINT,** which end it.
3. **Drawing a screen,** only when one arrives:
   - For each run, its style is converted once, then its text (control characters removed, as today) is split into characters with the terminal's width rule and written cell by cell into ultraviolet's grid.
   - Then the cursor is placed, and ultraviolet writes the difference from the last frame.
4. **Ending:**
   - On `session.closed`, EOF or a signal, the loop returns.
   - `Terminal.Stop` restores the terminal: it leaves the alternate screen, turns off the kitty flags, mouse modes and bracketed paste, shows the cursor and restores cooked mode.
   - Then `[exited]` or `[server exited]` is printed, as today.
   - A panic anywhere in the client is recovered, the terminal restored, and the panic re-raised, so the user sees the trace on a normal screen.

### Error paths

Unchanged from item 012.

### Shutdown and cleanup

- The attach goroutine owns the ultraviolet `Terminal` and stops it on every exit path, with a `defer` that also covers panics.
- The reader goroutine ends when the connection closes.

## What is needed

- **`internal/client/ui.go`:** the Bubble Tea model becomes an event loop over ultraviolet's `Terminal`, plus a `draw(screen)` that writes cells.
- **`internal/client/render.go`:**
  - `render` (screen → styled string) is replaced by drawing into cells.
  - `sgr` becomes a conversion to ultraviolet's style (`uv.Style`).
  - The color parsing (`colorOf`) and `Printable` stay.
- **`internal/client/keys.go`:** `keyOf` takes ultraviolet's key event; it is the same type underneath Bubble Tea's.
- **Their tests,** CLAUDE.md, and brief 012's last box (merged as PR #9).
- **`go.mod`:** `charm.land/bubbletea/v2` is removed, and ultraviolet becomes a direct dependency of the client too (it already is of the server). Nothing is added.
- **`internal/config`:** the first default, `EscapeDelay = 10 * time.Millisecond`, since CLAUDE.md §4 puts user-visible defaults there. It becomes a config key with config loading.

## Design

**Decision 1: what was measured, and how** (2026-12-02, in a private tmux, on this Mac).
- **Real gomux** while attached:
  - idle at a shell prompt (100×30): 13.6 MB;
  - btop redrawing (200×50): 16.5 MB;
  - 50 ms of CPU over 10 idle seconds.
- **Three small programs** outside the repo, each redrawing the same busy 200×50 screen at 60 fps for 3 s and then idling:

  | | Default | GOGC=50 | 8 MiB soft limit |
  |---|---|---|---|
  | Bubble Tea | 20.0 MB | 16.9 MB | 15.3 MB |
  | ultraviolet directly | 12.5 MB | 10.6 MB (9.5 MB idle) | 10.0 MB |
  | a bare Go program | 4.2 MB | | |
- **Why Bubble Tea costs more:** a fresh styled string (about 140 KB) and its parse into cells every frame, its message loop, and a render timer that ticks 60 times a second even when idle.

**Decision 2: ultraviolet directly, with GOGC=50 in the client.**
- It keeps everything Bubble Tea gave us that we use: raw mode, input decoding (the same key events and codes), the diffing renderer, the restore on exit, synchronized output, mode 2027, and color down-conversion.
- It adds a configurable escape timeout. Its default is 100 ms; we set 10 ms, tmux's value.
- **GOGC=50** (`debug.SetGCPercent`) applies only in the `gomux new` process. It keeps scaling with the screen size, unlike a fixed memory limit: a 1000×500 screen has over 100 MB of live cells, and an 8 MiB limit would make the collector run without pause.
- **Cost:** about 150–250 lines we now own, for what Bubble Tea's program did for us:
  - the event loop and signal handling;
  - recovering a panic and restoring the terminal;
  - the query for synchronized output.
- **Rejected:**
  - **Keeping Bubble Tea and tuning the collector:** at best 15–17 MB, the idle timer stays, and so does the 50 ms escape.
  - **Our own renderer with compact cells, like tmux's (decision 4):** the smallest, but it means owning color conversion, cursor movement and the terminal quirks ultraviolet already handles.
  - **tcell:** a new dependency, while ultraviolet is already in the binary.

**Decision 3: the escape delay becomes 10 ms.** That brings back CLAUDE.md §6.7's goal of 25 ms or less, which item 012 had to give up. With the kitty protocol there is no delay at all, as today. The value lives in `internal/config` as the first default, and becomes `general.escape_delay` (or similar) when config files arrive.

**Decision 4: our own renderer is noted, not built.** If 10 MB is still too much, the next step is compact cells: about 8–16 bytes instead of ultraviolet's 112, which is where tmux's 4 MB comes from. That's a self-contained later item, with this one's numbers as its baseline.

**Decision 5: gomux's own chrome** (status bar, borders, palette) will be drawn on the same ultraviolet screen, with code or with Lipgloss v2, whichever is smaller when it arrives. Lipgloss renders onto ultraviolet screens, so it stays possible, but that is checked then, not assumed now.

**CLAUDE.md changes:**
- §7: Bubble Tea comes out of the client row, recording the measurements and that Bubble Tea's own terminal layer is used directly.
- §6.7: how the client draws; the escape delay of 10 ms; no idle wakeups.
- §6.6: restoring the terminal through `Terminal.Stop`.
- §1: the gaps list (the escape delay).
- §8: a client memory target next to the idle-CPU one.

## Security

**Screen text from the server is still untrusted at the client.**
- Run text still passes through `Printable` before it becomes cells, and styles and the cursor are still parsed numbers.
- ultraviolet writes cell contents as given, as Bubble Tea did, so the stripping stays essential.
- A test keeps C0, DEL and C1 from reaching the grid.

Nothing else moves: the socket, the protocol, the autostart and the server are unchanged. Dropping a dependency only shrinks what's reviewed. `/security-review` runs anyway, since the code that writes to the user's terminal is rewritten.

## Test plan

- **The contract:** the end-to-end tests of item 012 pass unchanged.
  - They cover drawing the shell, typing, resize, exit with the terminal restored, `kill-server` while attached, two servers starting at once, a failed start, and the nesting guard.
  - They run nvim and btop inside a session.
- **Unit:**
  - **Drawing:** runs become exactly the expected cells (content, width, style) for every attribute, underline style and kind of color, and for wide characters. Control characters never reach a cell. A hidden cursor stays hidden, and the cursor's position is clamped.
  - **Keys:** an ultraviolet key event becomes `proto.Key`, with base and shifted codes.
  - **The loop,** run on a pipe console instead of a terminal: input goes to the server in order; `session.closed` and EOF end it with the right message; a panic restores the terminal.
- **Measured and recorded in the notes,** as in decision 1:
  - memory while btop runs and while idle;
  - CPU over 10 idle seconds, expected to be zero;
  - the escape delay in tmux (vim's Escape).
  - **Targets:** at most 11 MB with a busy 200×50 screen; no CPU while idle; a draw under 0.5 ms (benchmark).
- **The rest:** `go test -race ./...`, `-count=5` and a run under CPU load, gofmt, vet, staticcheck, govulncheck, every commit passing on its own, and test names compared.
- **By hand (you, in Ghostty):** the same check as item 012. Nothing should look or feel different, except Escape in Terminal.app or tmux.

## Done when

- [x] `gomux new` draws with ultraviolet directly, and Bubble Tea is gone from `go.mod`
- [x] Item 012's end-to-end tests pass unchanged
- [ ] Client memory at most 11 MB with a busy 200×50 screen: **not met**, 14 MB with btop (see the notes; the maintainer chose to ship and do the renderer next). No CPU while idle and a 10 ms escape delay: met
- [x] CLAUDE.md updated (see Design)
- [x] `go test -race ./...` and `govulncheck ./...` pass; `/security-review` and `/code-review` findings fixed or rejected with a reason here
- [x] CI green; merged with Rebase and merge

## Open questions

1. **Replace Bubble Tea, which CLAUDE.md §7 chose?**
   - Recommended: yes, for about half the memory, no idle wakeups, and a 10 ms Escape. It costs about 200 lines we own instead of Bubble Tea.
   - The alternative is to keep Bubble Tea with GOGC=50: 15–17 MB, idle wakeups, and 50 ms.
2. **Order:**
   - Recommended: 013 first (a small fix), then this one, then the sessions item, so attach and detach are built on the client they will keep.
   - The alternative, sessions first, would write the attach code twice.

## Notes after implementation

Deviations from this brief, and why.

**Measured** (2026-12-02, in a private tmux on this Mac, as in decision 1):

| | Bubble Tea (item 012) | This item | Target |
|---|---|---|---|
| Memory, idle at a prompt | about 9 MB | 9.4 MB | |
| Memory, btop at 200×50 | 15–16 MB | 14 MB | at most 11 MB: **not met** |
| CPU over 10 idle seconds | 50 ms | 0 | none: met |
| Escape reaching the pane, through tmux | 60 ms | 20 ms (a letter: 9 ms) | 10 ms delay: met |
| A frame where every cell changes (`BenchmarkDraw`) | 1.24 ms, 941 KB, 34,273 allocs | 0.63–0.70 ms, 155 KB, 8,242 allocs | under 0.5 ms: not met |

- **Why memory missed the target.** The prototype of decision 1 drew into one grid. The real client uses ultraviolet's `TerminalScreen`, which keeps three full grids of 112-byte cells (about 1.1 MB each at 200×50), and they are most of the live heap. GOGC=50 and GOMAXPROCS=2 saved 1–2 MB more; nothing else in this design could.
- **The maintainer's decision** (2026-12-02): ship this item as it is, and make the next item a client renderer without cell grids, prototyped and measured before its brief. CLAUDE.md §2 and §6.7 record it.
- **The draw target.** An ASCII fast path in `drawScreen` gained 6% and was dropped as not worth its code. The frame costs half of Bubble Tea's, and the next item replaces this path anyway.

**Deviations:**
- **Ultraviolet's own reset on `Stop` is muted,** and the client writes its own restore (`view.restore`). Ultraviolet's moves the cursor to the bottom row, so `[exited]` would print there instead of under the user's last command. The restore pops the kitty flags on the alternate screen that pushed them, as Bubble Tea did.
- **Nothing is drawn until the terminal answers its device-attributes query,** or 1 s passes (`answerWait`). Ultraviolet takes the mode-2027 answer on its own goroutine by writing to the screen, which the race detector showed isn't safe alongside the client's drawing.
- **SIGTERM and SIGINT print `[terminated]`,** so the user can tell them from the session ending.
- **The runtime settings** (GOGC=50, GOMAXPROCS=2) are set in `cmdNew`, not in the client package: they tune the whole process.
- **`keyOf` stayed in `ui.go`.** There was no `keys.go` in the client to change.

**Tests renamed** (`internal/client`; the names were compared before and after, and none disappeared without a successor):

| Before | After |
|---|---|
| `TestUpdateSendsInputInOrder` | `TestAttachSendsInputInOrder` (now on a real PTY, with kitty and Escape keys and a resize by SIGWINCH) |
| `TestUpdateQuitsWithHowTheSessionEnded`, `TestAttachRunsUntilTheSessionCloses`, `TestAttachEndsWhenTheServerGoes` | `TestAttachEndsAndRestoresTheTerminal` (session closed, server gone, SIGTERM; checks the exact restore) |
| `TestViewDrawsTheScreenAndCursor`, `TestRenderStylesEachRun`, `TestRenderJoinsLines` | `TestDrawStylesEachCell`, `TestDrawPutsCharactersInTheirColumns`, `TestDrawRemovesControlCharacters`, `TestPlaceCursorShowsMovesAndHidesIt` |
| `BenchmarkRender` | `BenchmarkDraw` |

New: `TestAttachDrawsOnATerminalThatNeverAnswers`, `TestAttachWaitsForTheTerminalsAnswers`, `TestAttachRestoresTheTerminalWhenItCantStart`, `TestRestoreUndoesWhatWasSet`, `TestModeReports`. The end-to-end tests in `cmd/gomux` are unchanged, name for name.

**`/security-review`:** no findings. It checked that run text still passes through `Printable` before it becomes cells, that styles, colors and the cursor reach escape sequences only as parsed numbers, that the client never sets a cell's hyperlink, and that everything else the client writes is fixed.

**`/code-review high`:** six findings, all fixed. Each fix's test was shown to fail without it.
1. **A failed `Start` left the terminal raw.** Ultraviolet's `Start` can fail after entering raw mode. `Attach` now calls `Stop` with the output muted (`TestAttachRestoresTheTerminalWhenItCantStart`).
2. **A late mode-2027 answer after the 1 s timeout** would be taken on ultraviolet's goroutine, writing to the screen while the client draws. When the timeout fires first, the client fixes the width method, which stops ultraviolet negotiating (the second half of `TestAttachDrawsOnATerminalThatNeverAnswers`).
3. **Query answers arriving after a quick exit reached the shell,** typed in and echoed. `Attach` now waits up to 1 s for them before restoring (`TestAttachWaitsForTheTerminalsAnswers`).
4. **A cursor style a pane set (a blinking block, say) stayed after exit.** This was already so with Bubble Tea. The client now resets the style if it ever sent one (`TestRestoreUndoesWhatWasSet`, and `placeCursor` reports it).
5. **The runtime settings were set inside the client library.** Moved to `cmdNew` (a nit; no test).
6. **Synchronized output was skipped on terminals reporting mode 2026 as permanently set.** Both reset and permanently set now count (`TestModeReports`).
