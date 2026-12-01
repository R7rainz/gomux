# 010 — Cheaper screens and no unused scrollback

Status: Done
Phase: 2 (CLAUDE.md §9)
Branch: `refactor/010-pane-cost`. It changes code, so it gets a PR (CLAUDE.md §14); this brief is the PR's first commit.
Issue: none

Approved 2026-12-01 ("continue", in reply to the request for approval), with the decisions in Open questions. Decision 2 changed at code review, approved the same day (Notes).

## What it does

This item follows up on item 009's measurements and its high-effort code review. Nothing new becomes visible, but each pane costs less.
- **Screens are cheaper to take.** A busy, colorful screen goes from about 1.8 ms and 23,000 allocations to a target of under 0.5 ms. Every screen sent to every client pays this cost, while holding the pane's lock.
- **A pane keeps no scrollback until something can show it.** `x/vt` keeps 10,000 lines by default, on each of its two screens. In a 200-column pane that grows to about 254 MB once it fills, and nothing can display it until Phase 5.

It also records a principle you set on 2026-12-01: **a pane must behave like your bare terminal.** gomux keeps tmux's model, with a server-owned PTY and an emulator, so work survives closing the terminal and panes can split. But it isn't a sandbox: it runs your shell, as you, with your environment and directory. Every difference from the bare terminal is a gap to close, and CLAUDE.md lists them.

The code review's open findings are settled here (Design, decision 4). Nothing from them needs code in this item.

**Out of scope:**
- **Emulator throughput.** `x/vt` processes about 6–8 MB/s of scrolling output. The cause is inside the library, and gomux can't change it without a fork (Design, decision 3). At review, `x/vt` v0.1.1 turned out to fix it; it gets its own item next (Notes).
- **Smaller screen messages** (binary frames, changed lines). Encoding is 0.3 ms and the size is fine on a local socket (decision 3).
- **Scrollback itself:** Phase 5, which picks how to store it.
- **Ctrl on non-Latin layouts, and Alt+Shift+digit** (review finding 5): the `gomux new` item (decision 4).

## Concepts

- **Snapshot.** A copy of what a pane shows, as runs of equally styled text (item 008, `proto.Screen`). Each client's writer takes one before sending a screen (item 009). While it's taken, the pane's lock is held, so the program's output waits.
- **Allocation.** Each new Go string or object handed to the garbage collector. Thousands per screen, up to 60 screens a second per client, show up as CPU in the collector. Read more: `go doc testing.B.ReportAllocs`.
- **Scrollback.** Lines that scrolled off the top of the screen, kept so you can scroll back to them. `x/vt` keeps each line as full cells of 112 bytes, so it costs roughly width × 112 bytes per line.

## Flows

Nothing changes in the flows of items 008 and 009. Only the work inside two steps gets cheaper:

1. **A pane starts** (`term.StartPane`, in the server's event loop): both of the emulator's screens are set to keep no scrollback, instead of 10,000 lines each (decision 2).
2. **A client's writer takes a snapshot** (`Pane.Snapshot`, writer goroutine, under the pane's lock). For each cell it now compares the cell's style with the previous cell's. It converts the style to protocol form only when it differs, instead of for every cell (decision 1). The result is identical.

### Error paths

None new. Neither change can fail.

### Shutdown and cleanup

Unchanged.

## What is needed

- **Changed files:**
  - `internal/term/pane.go`: `lineAt` converts styles only where they change; `colorOf` formats RGB without `fmt`; `StartPane` turns scrollback off on both screens.
  - `internal/term/pane_test.go`: the tests and a benchmark (Test plan).
  - `CLAUDE.md`, and the 009 brief's last box (CI green, merged as PR #6).
- **New types and functions:** in `pane.go`, `sameStyle`/`sameColor`, which compare two `x/vt` styles exactly (decision 1), and `screens`, which reaches `x/vt`'s two screens (decision 2).
- **Protocol, config, dependencies:** none.

## Design

**Decision 1: convert a style only when it changes.**
- **Today,** `lineAt` calls `styleOf` for every cell. That builds three color strings each time (`strconv`, and `fmt.Sprintf` for RGB), even when the cell looks exactly like the one before it. A 200×50 screen with a truecolor change every 4 cells takes 1.8 ms and 22,855 allocations. Encoding it to JSON takes only 0.3 ms.
- **Now,** each cell's `x/vt` style is compared with the previous cell's, and converted only when it differs.
  - **The comparison must be exact.** `x/vt`'s own `Style.Equal` matches colors by RGB, which would merge palette 9, palette 196 and `#ff0000` into one run (item 008 found this, and a test covers it).
  - **The comparison must never panic.** `==` on two `color.Color` values panics at run time if their type can't be compared, and here a panic would bring down the server. So the helper compares the color types `x/vt` actually produces (basic, indexed, RGBA) field by field. For any other type it reports "different", which falls back to converting, as today.
- **RGB** is formatted with a small hex encoder instead of `fmt.Sprintf`.
- **Target:** under 0.5 ms for that screen, measured by the benchmark. Both the pane's lock time and the writer's CPU drop by the same amount.
- **Rejected: a per-snapshot cache of converted colors.** It needs a map keyed by colors, with the same panic risk, and saves less: most cells repeat their neighbor's style.

**Decision 2: no scrollback until Phase 5.** Changed at code review and approved on 2026-12-01: the approved version set the main screen to one line and missed the alternate screen.
- Nothing can show scrollback before Phase 5 (copy mode, mouse wheel), but `x/vt` fills 10,000 lines regardless. Measured: +254 MB of heap after 12,000 lines in a 200-column pane, and about 15% lower throughput, because every new line once it's full moves all 10,000 entries along.
- **`x/vt` has its own scrollback on each of its two screens.** The alternate screen (vim, less) fills its own when the program scrolls (`DeleteLine`) or clears (ED 2). Test: 593 lines after 500 scrolled lines and 5 clears.
  - The brief first said the alternate screen kept none. That measurement was wrong: the emulator wasn't referenced after the writes, so the garbage collector freed it before the heap was read.
- **The API can't turn it off.** `SetScrollbackSize` ignores 0 and reaches only the main screen.
- **So `StartPane` reaches both screens through reflection** (`screens`) and sets their scrollback to nil. `x/vt` supports nil: every use of a screen's scrollback checks for it.
  - **It can't panic.** `screens` checks the field's type before converting the pointer.
  - **If an `x/vt` upgrade moves the screens,** `screens` returns nil, the main screen keeps a one-line cap, and `TestPaneKeepsNoScrollback` fails.
  - **It also works on v0.1.1,** where the field is still `[2]Screen`.
- The code says `shortcut: no scrollback, since nothing can show it; Phase 5 sets the configured size (general.scrollback)`.
- **Rejected at review:**
  - Accepting the alternate screen's scrollback and reporting it upstream: up to about 250 MB per vim pane until it's fixed.
  - Forking `x/vt`: a fork to maintain.
- **Rejected: keeping 10,000 lines "for later."** CLAUDE.md §4 rules out code for later, and here the cost is real: hundreds of MB per busy pane, for nothing.

**Decision 3: what isn't worth doing yet (measured, recorded in CLAUDE.md).**
- **Throughput:** `x/vt` takes about 6–8 MB/s of scrolling output (6.7 MB/s at 200×50, 7.8 MB/s at 80×24). A profile puts two thirds of the time in ultraviolet's `Buffer.DeleteLineArea`, which scrolls by copying every cell of every line one by one instead of moving whole lines. `cat` of a 100 MB file would take about 15 s, against about a second in a bare terminal. Programs that print at a normal rate (compilers, logs) don't come close.
  - The fix belongs upstream: move whole lines when a scroll covers the full width. Open questions, 1.
  - At review, `x/vt` v0.1.1 (released 2026-11-30) turned out to do exactly that: 92 MB/s at 200×50. See Notes.
- **The 4 MB parser buffer:** each emulator allocates 4 MB for OSC and DCS payloads. The heap counts it, but its pages are never touched, so it isn't in memory: measured 0.65 MB of real memory per 80×24 emulator. The size is fixed inside `x/vt`. No action.
- **Screen size:** 140 KB of JSON for the colorful screen. Encoding takes 0.3 ms, and decoding about 1.4 ms (measured with a generic decoder; the client's typed decoder will be faster). Over a local socket the size is no issue. The `gomux new` item measures the client's real cost. CLAUDE.md §6.8's binary-frame shortcut stays as it is.

**Decision 4: the code review's open findings (item 009, high effort).**
- **Finding 5 stays with the `gomux new` item:** Ctrl+С on a Russian layout types "с" instead of Ctrl+C, and Alt+Shift+1 sends `ESC 1` instead of `ESC !`.
  - The fix needs the key's base and shifted codes, which Bubble Tea reports only when the client asks your terminal for them. Adding the two protocol fields now, with nothing to send them, would be the "for later" code CLAUDE.md §4 rules out, and could only be tested with made-up keys.
  - In the `gomux new` item, the client turns the report on, the fields are added (an additive change, still protocol 1), and the server uses them. It's tested end to end there with real Bubble Tea key events.
- **Finding 2 stays rejected.** The event loop can't handle a request after `stop()`; the reasoning is in brief 009. Nothing new changes that.
- The other six findings were fixed in item 009.

**CLAUDE.md changes:**
- **§1:** the principle that a pane behaves like the bare terminal, and the known gaps:
  - colors (the terminal-colors item);
  - keys (kitty keyboard protocol; finding 5 in the `gomux new` item);
  - scrollback and search (Phase 5);
  - mouse (windows and panes);
  - images (a non-goal).
- **§2:** current state.
- **§6.6:** no scrollback on either screen until Phase 5, and how `StartPane` does it.
- **§6.7:** the new snapshot cost.
- **§7** (`x/vt` row): the throughput limit, v0.1.1, and the 4 MB parser buffer.
- **§9:** Phase 2 progress. Phase 5 also notes the throughput, alongside the scrollback memory already noted there.

## Security

**None touched.**
- No new input is read and no protocol, socket or process code changes.
- The snapshot change is internal and produces identical output. The tests compare it exactly, including the case where colors are kept apart.
- Lowering the scrollback reduces how much memory pane output can make the server hold (CLAUDE.md §13, "Pane output is untrusted"): from up to about 250 MB per screen to none.
- The panic-safe comparison (decision 1) and the masked hex encoder keep color sequences from crashing the server.
- `screens` uses `unsafe` only to reach `x/vt`'s own screens, after checking their type. It handles no input.
- No `/security-review` is needed (CLAUDE.md §13: no boundary touched), but govulncheck runs as usual.

## Test plan

**Unit** (`internal/term/pane_test.go`):
- `TestSnapshotTurnsCellsIntoStyledRuns` passes unchanged. It already checks that palette 9, palette 196 and `#ff0000` stay separate runs. New cases:
  - two RGB colors that differ in one channel split a run;
  - a basic and an indexed color with the same number merge, because they are one palette entry.
- **`BenchmarkSnapshot`**: the colorful 200×50 screen, with `ReportAllocs`. Before and after numbers go in the notes.
- **A line of every kind of style change** (every attribute, underline style and color kind) gives exactly the runs the old `lineAt` gave, kept as a fixed expected value.
- **`TestPaneKeepsNoScrollback`**: a pane prints on the main screen, then scrolls and clears on the alternate screen. Neither screen keeps any scrollback.
- **Regression proof** (CLAUDE.md §15): the scrollback test fails without the change.

**Everything else:**
- `go test -race ./...`, plus `-count=5` and a run under CPU load for `internal/term`. No concurrency changes, but snapshots run on writer goroutines.
- gofmt, `go vet` (darwin and linux), staticcheck and govulncheck are clean.
- Test names before and after: none removed.

**Manual:** none. Nothing is visible yet.

## Done when

- [x] A colorful 200×50 snapshot takes under 0.5 ms (benchmark), with identical output
- [x] Panes keep no scrollback on either screen
- [x] CLAUDE.md records the bare-terminal principle, its gaps and the measured limits
- [x] `go test -race ./...` and `govulncheck ./...` pass
- [x] `/code-review` findings fixed or rejected with a reason here
- [x] CI green; merged with Rebase and merge (PR #7)

## Open questions

None left. Both were answered at review on 2026-12-01, as recommended, and both changed during implementation:

1. **Report the scrolling cost upstream?** Yes, at first. It's no longer needed: `x/vt` v0.1.1 already moves whole lines. It is replaced by the `x/vt` upgrade item, next (answered 2026-12-01).
2. **One line of scrollback until Phase 5?** Yes, at first. At code review it became no scrollback on either screen, reached through reflection (decision 2; approved 2026-12-01).

## Notes after implementation

**Deviations from the design above:**
- **Scrollback is off on both screens, not one line on the main screen** (decision 2). The code review found the alternate screen's own scrollback. You chose to reach it through reflection (`screens`) over accepting it or forking `x/vt`.
- **`x/vt` v0.1.1 fixes the throughput limit.** It came out on 2026-11-30, the day before this item, and was found while checking whether it fixed the alternate screen (it doesn't).
  - Measured in a throwaway worktree: 91.9 MB/s at 200×50 and 94.9 MB/s at 80×24, against 6.6 and 11.0 on v0.1.0.
  - It also encodes modified keys itself, which overlaps `keys.go`. `TestKeysLegacyTerminalsLackTypeNothing` hangs on it: an unknown key no longer makes the one empty pipe write the test waits for.
  - You chose to make it its own item, next, instead of folding it in here or waiting. The upstream report (Open questions, 1) is dropped.
- **The test plan's basic and indexed colors merge, not stay apart.** Both become palette entry `1` in the protocol, as they did before this item. The brief was wrong; the test was right.
- **The style test pins one line of every kind of style change,** not a full screen. Its expected runs were generated by running the same input through `main`'s `lineAt`.
  - It first checked each run against `styleOf`. The second review pointed out that a bug in `styleOf` itself would then pass.
  - The pinned version fails with a broken hex encoder, which the first version couldn't catch.
- **The hex encoder masks each channel** (code review). A color type whose `RGBA()` broke the 16-bit contract would have indexed past the table and panicked a snapshot.
- **Status went from Approved straight to Done.** It should have said In progress during implementation (second code review).

**Measured** (`BenchmarkSnapshot`, 200×50 with a truecolor change every 4 cells, Apple M-series, 5 runs each):

| | Time | Memory | Allocations |
|---|---|---|---|
| Before | 1.70 ms | 706 KB | 22,851 |
| Converting only changed styles | 0.53 ms | 586 KB | 7,851 |
| Plus the hex encoder (final) | 0.21 ms | 586 KB | 7,851 |

What's left is mostly the run strings and the color strings for each run. JSON encoding of the same screen takes about 0.3 ms, so encoding now costs more than the snapshot.

**Regression proofs** (each test run against the code without the change):
- `TestPaneKeepsNoScrollback`:
  - without any change, the main screen keeps 1,977 lines;
  - with only the first version's one-line cap, the alternate screen keeps 593.
- `TestOddColorsCannotPanic` panics (index out of range) on the unmasked encoder.
- The snapshot tests fail when `sameColor` treats every color as equal, and when `sameStyle` ignores attributes.
- `TestSnapshotOfEveryStyleKind` fails when the hex encoder is broken.

**Checks run:**
- `go test -race ./...`, and `-count=5` of `internal/term` and `internal/server`, both normally and under CPU load (12 × `yes`).
- gofmt, `go vet` and staticcheck for darwin and linux, and govulncheck.
- Every commit builds and passes on its own.
- Test names compared with `main`: none removed, three added.

**`/security-review`:** not run. No trust boundary is touched (Security above; CLAUDE.md §13).

**`/code-review`** (high, run twice):
- **First pass:** 3 findings, all fixed.
  1. The alternate screen keeps its own scrollback. Fixed as decision 2 now describes; the brief's claim was wrong.
  2. The brief and the tests disagreed. Fixed in this brief.
  3. The hex encoder could panic on an out-of-contract color. Fixed, with `TestOddColorsCannotPanic`.
- **Second pass:** no correctness bugs, 6 small findings. Four were fixed and two rejected.
  - **Fixed:**
    - The brief didn't match the code (fixed here).
    - The test plan's basic and indexed colors (fixed here).
    - The style test used the code under test as its reference (now pinned, see deviations).
    - The status line (fixed here).
  - **Rejected: log a warning if `screens` can't reach `x/vt`'s screens.**
    - `internal/term` has no logger, and this would be its only use.
    - The guard is `TestPaneKeepsNoScrollback`. CI runs it on every push, so an `x/vt` upgrade that moves the screens can't merge.
  - **Rejected: move "mark 009 merged" to `main`.**
    - The agent doesn't push `main` (CLAUDE.md §14).
    - Item 008's box was ticked the same way, in item 009's PR (commit 482f127).
