# 010 — Cheaper screens and no unused scrollback

Status: Approved
Phase: 2 (CLAUDE.md §9)
Branch: `refactor/010-pane-cost`. It changes code, so it gets a PR (CLAUDE.md §14); this brief is the PR's first commit.
Issue: none

Approved 2026-12-01 ("continue", in reply to the request for approval), with the decisions in Open questions.

## What it does

This item follows up on item 009's measurements and its high-effort code review. Nothing new becomes visible, but each pane costs less.
- **Screens are cheaper to take.** A busy, colorful screen goes from about 1.8 ms and 23,000 allocations to a target of under 0.5 ms. Every screen sent to every client pays this cost, while holding the pane's lock.
- **A pane keeps no scrollback until something can show it.** `x/vt` keeps 10,000 lines by default. In a 200-column pane that grows to about 254 MB once it fills, and nothing can display it until Phase 5.

It also records a principle you set on 2026-12-01: **a pane must behave like your bare terminal.** gomux keeps tmux's model, with a server-owned PTY and an emulator, so work survives closing the terminal and panes can split. But it isn't a sandbox: it runs your shell, as you, with your environment and directory. Every difference from the bare terminal is a gap to close, and CLAUDE.md lists them.

The code review's open findings are settled here (Design, decision 4). Nothing from them needs code in this item.

**Out of scope:**
- **Emulator throughput.** `x/vt` processes about 6–8 MB/s of scrolling output. The cause is inside the library, and gomux can't change it without a fork (Design, decision 3).
- **Smaller screen messages** (binary frames, changed lines). Encoding is 0.3 ms and the size is fine on a local socket (decision 3).
- **Scrollback itself:** Phase 5, which picks how to store it.
- **Ctrl on non-Latin layouts, and Alt+Shift+digit** (review finding 5): the `gomux new` item (decision 4).

## Concepts

- **Snapshot.** A copy of what a pane shows, as runs of equally styled text (item 008, `proto.Screen`). Each client's writer takes one before sending a screen (item 009). While it's taken, the pane's lock is held, so the program's output waits.
- **Allocation.** Each new Go string or object handed to the garbage collector. Thousands per screen, up to 60 screens a second per client, show up as CPU in the collector. Read more: `go doc testing.B.ReportAllocs`.
- **Scrollback.** Lines that scrolled off the top of the screen, kept so you can scroll back to them. `x/vt` keeps each line as full cells of 112 bytes, so it costs roughly width × 112 bytes per line.

## Flows

Nothing changes in the flows of items 008 and 009. Only the work inside two steps gets cheaper:

1. **A pane starts** (`term.StartPane`, in the server's event loop): the emulator is created with a scrollback of one line instead of 10,000 (decision 2).
2. **A client's writer takes a snapshot** (`Pane.Snapshot`, writer goroutine, under the pane's lock). For each cell it now compares the cell's style with the previous cell's. It converts the style to protocol form only when it differs, instead of for every cell (decision 1). The result is identical.

### Error paths

None new. Neither change can fail.

### Shutdown and cleanup

Unchanged.

## What is needed

- **Changed files:**
  - `internal/term/pane.go`: `lineAt` converts styles only where they change; `colorOf` formats RGB without `fmt`; `StartPane` caps the scrollback.
  - `internal/term/pane_test.go`: the tests and a benchmark (Test plan).
  - `CLAUDE.md`, and the 009 brief's last box (CI green, merged as PR #6).
- **New types and functions:** one small helper in `pane.go` that compares two `x/vt` styles exactly (decision 1).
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

**Decision 2: one line of scrollback until Phase 5.**
- Nothing can show scrollback before Phase 5 (copy mode, mouse wheel), but `x/vt` fills 10,000 lines regardless. Measured: +254 MB of heap after 12,000 lines in a 200-column pane, and about 15% lower throughput, because every new line once it's full moves all 10,000 entries along.
- `x/vt` can't turn scrollback off: `SetScrollbackSize` ignores 0. So `StartPane` sets it to 1. The code says `shortcut: one line, because x/vt ignores 0; Phase 5 sets the configured size (general.scrollback)`.
- **Checked:** the alternate screen (vim, less) doesn't fill a scrollback of its own (measured: no growth after 12,000 scrolled lines).
- **Rejected: keeping 10,000 lines "for later."** CLAUDE.md §4 rules out code for later, and here the cost is real: hundreds of MB per busy pane, for nothing.

**Decision 3: what isn't worth doing yet (measured, recorded in CLAUDE.md).**
- **Throughput:** `x/vt` takes about 6–8 MB/s of scrolling output (6.7 MB/s at 200×50, 7.8 MB/s at 80×24). A profile puts two thirds of the time in ultraviolet's `Buffer.DeleteLineArea`, which scrolls by copying every cell of every line one by one instead of moving whole lines. `cat` of a 100 MB file would take about 15 s, against about a second in a bare terminal. Programs that print at a normal rate (compilers, logs) don't come close.
  - The fix belongs upstream: move whole lines when a scroll covers the full width. Open questions, 1.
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
- **§6.6:** scrollback is one line until Phase 5.
- **§6.7:** the new snapshot cost.
- **§7** (`x/vt` row): the throughput limit and the 4 MB parser buffer.
- **§9:** Phase 2 progress. Phase 5 also notes the throughput, alongside the scrollback memory already noted there.

## Security

**None touched.**
- No new input is read and no protocol, socket or process code changes.
- The snapshot change is internal and produces identical output. The tests compare it exactly, including the case where colors are kept apart.
- Lowering the scrollback reduces how much memory pane output can make the server hold (CLAUDE.md §13, "Pane output is untrusted"): from up to about 250 MB per pane to one line.
- The panic-safe comparison (decision 1) keeps hostile color sequences from crashing the server.
- No `/security-review` is needed (CLAUDE.md §13: no boundary touched), but govulncheck runs as usual.

## Test plan

**Unit** (`internal/term/pane_test.go`):
- `TestSnapshotTurnsCellsIntoStyledRuns` passes unchanged. It already checks that palette 9, palette 196 and `#ff0000` stay separate runs. New cases:
  - two RGB colors that differ in one channel split a run;
  - a basic and an indexed color with the same number stay separate.
- **`BenchmarkSnapshot`**: the colorful 200×50 screen, with `ReportAllocs`. Before and after numbers go in the notes.
- **A full screen of varied styles** (every attribute, underline style and color kind) gives exactly the same `proto.Screen` as before the change. The test is checked against the old `lineAt`, then kept as a fixed expected value.
- **`TestPaneKeepsNoScrollback`**: after a pane prints 2,000 lines, `ScrollbackLen()` is at most 1.
- **Regression proof** (CLAUDE.md §15): the scrollback test fails without the cap.

**Everything else:**
- `go test -race ./...`, plus `-count=5` and a run under CPU load for `internal/term`. No concurrency changes, but snapshots run on writer goroutines.
- gofmt, `go vet` (darwin and linux), staticcheck and govulncheck are clean.
- Test names before and after: none removed.

**Manual:** none. Nothing is visible yet.

## Done when

- [ ] A colorful 200×50 snapshot takes under 0.5 ms (benchmark), with identical output
- [ ] Panes keep at most one line of scrollback
- [ ] CLAUDE.md records the bare-terminal principle, its gaps and the measured limits
- [ ] `go test -race ./...` and `govulncheck ./...` pass
- [ ] `/code-review` findings fixed or rejected with a reason here
- [ ] CI green; merged with Rebase and merge

## Open questions

None left. Both were answered at review on 2026-12-01, as recommended:

1. **Report the scrolling cost upstream?** Yes, as an issue on `charmbracelet/ultraviolet` after this item, with the profile and the numbers. Posting is public, so its text is shown to you before it's posted. Until it's fixed, gomux lives with 6–8 MB/s.
2. **One line of scrollback until Phase 5?** Yes (decision 2).

## Notes after implementation

Deviations from this brief, and why.
