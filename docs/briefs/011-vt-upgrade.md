# 011 — Upgrade x/vt to v0.1.1

Status: Done
Phase: 2 (CLAUDE.md §9)
Branch: `build/011-vt-upgrade`. It changes code, so it gets a PR (CLAUDE.md §14); this brief is the PR's first commit.
Issue: none

Approved 2026-12-01 ("we can upgrade now", in reply to the request for approval), with the decisions in Open questions.

## What it does

Panes take the `x/vt` terminal emulator from v0.1.0 to v0.1.1, released on 2026-11-30.
- **Output gets about 4× faster end to end.** Measured:
  - 100 MB of scrolling text through a real 200×50 pane takes 3.5 s instead of 15.2 s.
  - The program producing it (`tr | fold`) needs about 4 s on its own, so gomux now keeps up with the program instead of slowing it down.
  - The emulator alone goes from 6.6 to 92 MB/s.
  - This closes the "output speed" gap in CLAUDE.md §1, which lists how a pane differs from the bare terminal.
- **Nothing else visible changes.** Keys, pastes and screens behave exactly as before; the existing tests pin them.
- **gomux stops duplicating what `x/vt` now does itself:**
  - Its own encoding of modified cursor, editing and function keys (Ctrl+Left and the like): `x/vt` now sends the same bytes.
  - Its workaround for a v0.1.0 race in `Close`, which v0.1.1 fixed.

**Out of scope:**
- **The kitty keyboard protocol:** still an upstream TODO in v0.1.1.
- **The alternate screen's scrollback:** v0.1.1 still gives no API for it, so item 010's reflection stays (it still works: the screens field is unchanged).
- **Mouse:** the windows-and-panes item.
- **Capping the length of character clusters from pane output** (Security): Phase 5.

## Concepts

- **The reply pipe and the paste barrier.**
  - Keys don't go to the program directly. The emulator encodes them into an in-memory pipe (`io.Pipe`), and a goroutine per pane (the reply drain) hands what it reads to the PTY (`Term.Write`).
  - A paste skips the pipe and goes to `Term.Write` in one piece, so it is accepted or refused whole (item 008).
  - So a paste could overtake keys typed just before it, which the drain has read but not yet passed on. To prevent that, `Pane.Paste` first writes nothing into the pipe.
  - `io.Pipe` hands even an empty write over only when the reader asks for more, which the drain does only after passing on everything before it. That empty write is the barrier.
  - Read more: `go doc io.Pipe`.
- **Fast paths.** v0.1.1 gets its speed from shortcuts for the common cases:
  - printing runs of plain ASCII without the byte-by-byte parser;
  - scrolling by moving whole lines instead of copying every cell;
  - remembering the clusters of non-ASCII characters it has seen.

  Its "reference" mode turns them off, and its tests check on random streams that both modes give the same screen.
- **Dependency review** (CLAUDE.md §13). Before a dependency changes, read what changed (maintenance, license, what it pulls in), especially code that handles untrusted input. Pane output is untrusted, and the emulator parses all of it.

## Flows

The flows of items 008–010 don't change. Three steps inside them change how they work, not what they do:

1. **A paste** (`Pane.Paste`, the server's event loop): the empty barrier write goes straight into the pipe (`emu.InputPipe().Write(nil)`), not through `emu.SendText("")`. v0.1.1's `SendText` drops empty writes, which would remove the barrier (Design, decision 2).
2. **A key** (`Pane.SendKey`, event loop): a cursor, editing or function key with Shift, Alt or Ctrl goes to `x/vt` with its modifiers, and `x/vt` sends xterm's `CSI 1;m` form. Everything else `keys.go` does still happens first (decision 3). A key that types nothing now writes nothing at all, rather than an empty write.
3. **A pane's program ends** (the goroutine waiting on `Term.Done()`): it calls `emu.Close()`, which ends the reply drain, instead of closing the emulator's input pipe behind its back (decision 4).

### Error paths

None new. As before, keys and pastes after the program has ended are dropped (`SendKey`) or refused with `ErrExited` (`Paste`). `TestPaneKeepsLastScreenAfterExit` covers both.

### Shutdown and cleanup

Unchanged, apart from step 3 above.

## What is needed

- **`go.mod` / `go.sum`:** `github.com/charmbracelet/x/vt` v0.1.0 → v0.1.1. No other module changes; v0.1.1's own `go.mod` is identical to v0.1.0's.
- **`internal/term/pane.go`:** the paste barrier (decision 2), and `emu.Close()` (decision 4).
- **`internal/term/keys.go`:**
  - The `CSI 1;m` builder goes; `xtermKeys` becomes a plain list of the keys legacy terminals have.
  - `sendKey` writes nothing for a key that types nothing.
- **`internal/term/keys_test.go`:** the `typed` helper reads up to an end marker instead of exactly one pipe write (decision 5).
- **`internal/term/pane_test.go`:** `TestPasteKeepsOrderWithKeys` gets more rounds (Test plan).
- **`CLAUDE.md`:**
  - §1: the output-speed gap closes;
  - §2 and §9: progress;
  - §6.3: the `Close` caveat is gone, and the barrier;
  - §6.7: what `keys.go` still does;
  - §7: the `x/vt` row;
  - §13 and §9 Phase 5: cluster length.
- **Brief 010's last box** (CI green, merged as PR #7).
- **Protocol, config, new dependencies:** none. The pinned key codes don't move: ultraviolet stays at the same version.

## Design

**Decision 1: upgrade now, after reviewing the whole diff.** v0.1.1 is one day old, so the review replaces the usual wait for a release to settle.
- **Size:** 681 lines added and 134 removed in 11 source files, plus tests. Same MIT license, an identical `go.mod`, so no new modules. It is fetched through the Go module proxy and checked against `go.sum`.
- **What changed:**
  - **The fast paths** (see Concepts).
  - **Cached modes:** a few modes are now cached in fields instead of looked up in a map. Every mode change goes through `setMode`, which updates them, including the full reset (`ESC c`).
  - **A cluster cache:** at most 4,096 entries (Security).
  - **Scrollback:** a ring buffer; every use still checks for nil, which item 010 relies on.
  - **Keys:** its own encoding of modified keys (decision 3).
  - **`Close` and empty writes:** an atomic `closed` flag, and empty input writes are skipped (decisions 2 and 4).
  - **`SafeEmulator`:** locking changes. gomux doesn't use it.
  - **Mouse encoding:** unchanged in behavior.
- **Upstream's own suite passes with `-race`.** It includes a randomized test that runs 300 random streams through both the fast and the reference implementation and compares every cell, the bookkeeping, and the cached modes.
- **Ours passes too,** except one test helper (decision 5) and a race the barrier fix closes (decision 2).
- **Rejected: waiting two weeks for v0.1.1 to settle.** The diff is small enough to read whole, and it closes the largest measured gap from the bare terminal.

**Decision 2: restore the paste barrier by writing to the pipe directly.**
- **Found while trying v0.1.1:** `TestPasteKeepsOrderWithKeys` failed within 100 runs, and under CPU load within a few. A paste overtook a key typed before it ("acb" instead of "abc").
  - The cause: v0.1.1 skips empty input writes, because "they would block until the next read". That block is exactly what the barrier needs.
- **The fix:** write the empty barrier to `emu.InputPipe()`, the pipe's writer, which v0.1.1 doesn't filter.
- **Prototyped:** 100 of 100 runs pass, both normally and under CPU load.
- **Rejected:**
  - **Pastes through the pipe as well.** The drain passes on what it reads in 4 KiB pieces, so a paste could be cut or lose its closing bracket. Item 008 moved pastes off the pipe for exactly that reason.
  - **A marker byte through the pipe.** It would reach the program.

**Decision 3: let `x/vt` encode modified keys; keep the rest of `keys.go`.**

| | v0.1.1 alone | gomux's `keys.go` before it |
|---|---|---|
| Modified arrows, Home/End, Insert/Delete, Page Up/Down, F1–F12 → `CSI 1;m` | yes, same bytes, same keys | **now handed to `x/vt`** |
| Shift/Ctrl+Enter → Enter; Ctrl+Shift+letter → Ctrl+letter | yes | kept: ours covers Tab, Backspace and Escape too |
| Ctrl+Backspace → `^H` | yes, but drops Alt | kept: Alt+Ctrl+Backspace sends `ESC ^H` |
| Ctrl+digits and Ctrl+/ (xterm's control codes) | no | kept |
| Shift+letter reported without text | no | kept |
| Numpad keys with Num Lock off, lock-key bits | no | kept |
| Keys legacy terminals lack (F13, Menu…) | types U+FFFD | kept: types nothing |

- About a dozen lines go, net. `TestKeysTypeWhatXtermSends` still pins the exact bytes, so a later `x/vt` that changed them would fail it.
- **Rejected: keeping our own builder.** It would duplicate code that now lives where key encoding belongs.

**Decision 4: `emu.Close()` replaces the v0.1.0 workaround.**
- In v0.1.0, `Close` set an unsynchronized flag that `Read` checked, a race the race detector found (CLAUDE.md §6.3). So gomux closed the emulator's input pipe through a type assertion instead.
- v0.1.1 made the flag atomic, so `Close` is safe while the drain reads. It does the same thing, closing the pipe, through the public API, and drops a type assertion that would panic if `InputPipe`'s type ever changed.
- **Prototyped:** `-race -count=5` of `internal/term` and `internal/server` pass.

**Decision 5: the key-test helper reads up to an end marker.** It used to read exactly one pipe write per key, which relied on a key that types nothing still making an empty write. Now it sends the byte `0xff` after the key, which never occurs in UTF-8, and reads up to it.

**CLAUDE.md changes:** the sections listed under What is needed. §1's gap list drops output speed: the measured end-to-end rate is now the program's own.

## Security

**Pane output is untrusted** (CLAUDE.md §13), and the emulator parses all of it, so the new parsing code was reviewed (decision 1):
- **The cluster cache is bounded.** At most 4,096 clusters are kept, and a cluster can't outlast the write it arrived in, at most one 32 KB PTY read. So a hostile stream can make a pane hold up to about 128 MB in the cache until the pane ends.
  - That isn't a new kind of exposure: a pane's cells could already each hold a cluster that long, in v0.1.0 too.
  - Capping cluster length is recorded for Phase 5 (CLAUDE.md §9, §13).
- **Query replies are unchanged** (`TestPaneAnswersQueriesButNotHostileOnes` passes), and so is mouse encoding.
- **Paste sanitizing is unchanged.** Paste ordering is restored (decision 2), so a paste can't overtake the keys typed before it.

**Supply chain:**
- The official module path, through the Go module proxy, checked against `go.sum` and the checksum database.
- Same license, and no new modules.
- govulncheck runs as usual.

**`/security-review`** runs before the PR, since the change touches how pane output is parsed.

## Test plan

**The existing tests are the contract.** They all pass on v0.1.1, unchanged except the `typed` helper (decision 5) and the extra rounds below. Test names are compared before and after.
- **Keys:** `TestKeysTypeWhatXtermSends`, `TestEveryKeyCombinationTypesSomething` (every common key with every Shift/Alt/Ctrl combination) and `TestKeysLegacyTerminalsLackTypeNothing`, now running through `x/vt`'s encoder for modified keys.
- **Paste order:** `TestPasteKeepsOrderWithKeys` goes from 20 to 200 rounds, so a single run is likelier to catch a reordering.
  - **Regression proof** (CLAUDE.md §15): on v0.1.1 without the barrier fix it fails. The notes record how often one run catches it.
  - With the fix it passes 100 runs in a row, normally and under CPU load.
- **Scrollback:** `TestPaneKeepsNoScrollback` passes, which shows item 010's reflection still reaches both screens.
- **Snapshots:** `TestSnapshotOfEveryStyleKind` and the other snapshot tests pass, so screens come out the same.
- **The shell matrix** (sh, dash, bash, zsh, fish, nushell) passes locally and in CI.

**Everything else:**
- `go test -race ./...`, plus `-count=5` and a run under CPU load for `internal/term` and `internal/server`.
- gofmt, `go vet` and staticcheck (darwin and linux), and govulncheck.
- Every commit builds and passes.
- **Measured** (notes): the emulator's throughput, and 100 MB through a real pane, on both versions.

**Manual:** none. Nothing draws a pane yet.

## Done when

- [x] gomux builds on `x/vt` v0.1.1, with no other module changes
- [x] Every existing test passes; paste order holds in 100 runs, also under load
- [x] `keys.go` leaves modified-key encoding to `x/vt`; `Pane` uses `emu.Close()`
- [x] CLAUDE.md updated (see What is needed)
- [x] `go test -race ./...` and `govulncheck ./...` pass; `/security-review` and `/code-review` findings fixed or rejected with a reason here
- [x] CI green; merged with Rebase and merge (PR #8)

## Open questions

None left. Both were answered at review on 2026-12-01:

1. **Upgrade now, one day after the release?** Yes ("we can upgrade now").
2. **Hand modified-key encoding to `x/vt`?** Yes, as recommended (decision 3). The approval named no change to the brief.

## Notes after implementation

**Deviations from the design above:**
- **`TestPasteKeepsOrderWithKeys` changed more than its round count.** At 200 rounds the 600 characters wrap across screen lines, so the screen can't be compared. The program now writes what it reads to a file and creates a flag file when done (CLAUDE.md §15), and the test compares the file exactly.
- **Commit order.** The test changes and the barrier change landed before the version bump, and both work on v0.1.0 too. So no commit has the reordering bug, and every commit passes on its own.
- **`Paste`'s comment changed.** It describes what `x/vt`'s own `Paste` does, which v0.1.1 changed: it now goes through the reply pipe in one write, which the drain still passes on in pieces.
- **One test was added** at code review: `TestModifiedArrowsIgnoreCursorKeyMode` (see below).

**Measured** (this machine, 1 s per emulator run):

| | v0.1.0 | v0.1.1 |
|---|---|---|
| Emulator alone, 200×50 | 6.6 MB/s | 91.4 MB/s |
| Emulator alone, 80×24 | 11.0 MB/s | 95.3 MB/s |
| 100 MB of `tr | fold` output through a real 200×50 pane | 15.2 s | 3.7 s |

- The same pipeline into `/dev/null` takes about 4 s on its own, so on v0.1.1 the pane is no longer the bottleneck.
- `BenchmarkSnapshot` is unchanged at 0.21 ms.

**Regression proof** (CLAUDE.md §15): on v0.1.1 with the old barrier (`SendText("")`), a single run of the 200-round paste test failed 47 times out of 50. With 20 rounds it had failed less than once in 20 runs. With the fix it passes 100 runs in a row, normally and under CPU load.

**Checks run:**
- `go test -race ./...`, plus `-count=5` of `internal/term` and `internal/server`, both normally and under CPU load (12 × `yes`).
- gofmt, `go vet` and staticcheck for darwin and linux, and govulncheck; `go mod verify`.
- The shell matrix with sh, dash, bash, zsh and fish (nushell isn't installed here; macOS CI runs it).
- Upstream `x/vt` v0.1.1's own suite with `-race`.
- Every commit builds and passes on its own.
- Test names compared with `main`: all 182 still pass, and one was added.

**`/security-review`:** no findings.
- **Can pane output type into the shell?** Every write to the emulator's input pipe was listed for both versions. The ones pane output can reach are the same in both: device attributes, status and cursor reports, mode reports, OSC 10/11/12 color replies, and in-band resize. All are numbers or fixed strings. The query, OSC, DCS and APC handlers didn't change.
- **The new fast paths** only print complete ASCII runs and complete UTF-8 characters, and never interpret a sequence or reply.
- **The paste barrier** still waits for the drain. Paste text is still stripped before it is bracketed, and still goes to the Term in one write.
- **`Close`** opens no new write path.
- **Key encoding** builds the same fixed sequences from a table.
- The cluster cache is per emulator, so nothing is shared between panes.

**`/code-review`** (high): no correctness bugs, 4 small findings, all fixed:
1. This brief's status and boxes didn't match CLAUDE.md (fixed here, at close).
2. A test comment still named Shift+Enter and Ctrl+Left as keys `x/vt` sends nothing for. It now names Ctrl+2 and Shift+Escape, which raw v0.1.1 was checked to type nothing for.
3. Nothing pinned modified arrows with application cursor keys on (vim and nvim turn them on), now that `x/vt` encodes them.
   - Added `TestModifiedArrowsIgnoreCursorKeyMode`: Ctrl+Left gives `CSI 1;5D` while plain Left gives `ESC O D`.
   - It fails when the modifiers are dropped before `x/vt` sees them.
4. The `typed` helper would spin forever if the pipe ever failed. It now stops on a read error, and the comparison fails instead.
