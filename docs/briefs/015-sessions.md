# 015 — Sessions: attach, detach, kill, rename

Status: Done
Phase: 3 (CLAUDE.md §9)
Branch: `feat/015-sessions`. Feature work, so it gets a PR (CLAUDE.md §14); this brief is the PR's first commit.
Issue: none

Approved 2026-12-03 ("approved, go with your recommendations"): `S` and `R` wait for phase 4, and attaching takes the session over.

## What it does

**You can leave a session and come back to it.** Closing the terminal, or detaching, leaves your programs running, and attaching shows them again, screen intact.

```
$ gomux                  # attach to "main", creating it if it's missing
$ gomux attach api       # attach to a session by name
$ gomux attach           # attach to the session used last
    ` then d             # inside: detach; the session keeps running
$ gomux kill api         # end a session and every program in it
$ gomux rename api web   # rename a session
$ gomux detach           # inside a pane: detach the terminal showing its session
```

- **The prefix key arrives: the backtick `` ` ``.** Press it, then:
  - `d` detaches. gomux prints `[detached (from session main)]` and exits with 0, as tmux does.
  - `` ` `` again types one backtick.
  - `Esc`, or a key with no action yet, cancels.
- **Reattaching shows the screen as it is now.** Programs kept running while no one watched, and full-screen apps (nvim, btop) redraw at your terminal's size.
- **Attaching to a session that another terminal shows moves it here.** The other terminal prints `[detached (from session main)]` (Open questions, 2).
- **`gomux kill`** returns once every program in the session is gone, like `kill-server`.
- **This meets Phase 3's exit criterion:** close the terminal, reattach, and the process is still running with its screen intact.
- **It records the maintainer's decisions of 2026-12-03 in CLAUDE.md** (Design, decision 8):
  - features first;
  - the backtick prefix and the Neovim-style keys;
  - the mouse on a par with the keyboard;
  - the config file's style.

**Out of scope:**
- **`S` (switch session) and `R` (rename session) inside gomux.** They need a list and a text prompt drawn over the pane, which arrive with the which-key popup in phase 4 (Open questions, 1). Until then: detach, then `gomux attach other` or `gomux rename`.
- **The rest of the approved keys** (`h` `j` `k` `l`, splits, windows): phase 4.
- **The which-key popup and the help screen:** proposed for phase 4, the windows-and-panes item decides.
- **Two terminals showing one session at once:** phase 5, "multiple clients".
- **A status bar showing the session's name:** phase 4.
- **Changing the prefix or the default session's name.** Both are defaults in `internal/config` until the config file arrives (phase 6). On keyboards where the backtick is a dead key (German, US-International), the prefix takes two strokes until then: `` ` `` and Space.
- **`gomux new -A`** (attach if the session exists): plain `gomux` does that for `main`.

## Concepts

- **Attached and detached.**
  - A session belongs to the server, not to a terminal. A client *attached* to it draws it and sends it your keys.
  - Detaching ends only the client. The shell, its programs and the pane's screen, kept by the server's emulator since item 008, stay as they are.
  - Attaching later sends the current screen, then every change, as `gomux new` does today.
  - Read more: tmux(1), `attach-session` and `detach-client`.
- **The prefix key.**
  - A multiplexer needs keys of its own without taking any away from programs. It claims one key, the prefix, and gives the key after it a meaning. To type the prefix itself, you press it twice.
  - tmux's prefix is Ctrl-b and screen's is Ctrl-a. Many screen users set the backtick (`escape ``).
  - In gomux the client catches it before it would become an `input.key` event. A paste arrives as one paste event, never as keys, so pasted backticks are never caught.
- **Killing a session** is killing its pane, as `kill-server` does today (CLAUDE.md §6.6):
  - SIGHUP to its process group, which is what closing a terminal window sends;
  - SIGKILL to whatever is left after 2 s.
  - That can take seconds, and the server's event loop must never wait (CLAUDE.md §6.3), so the kill runs on its own goroutine.

## Flows

```
gomux attach api ── session.attach {name, cols, rows} ──▶ server loop: find "api", detach its other terminal,
                 ◀── reply {name}, then pane.screen ──────  resize the pane to this terminal, attach

` d ── client.detach ──▶ server loop: detach ── session.detached {name} ──▶ client: restore the terminal,
                                                                            print [detached (from session api)]
```

### Happy paths

All server steps run on the event loop, the only goroutine that touches sessions (CLAUDE.md §6.3).

1. **`gomux attach [name] [--force]`** (client, `cmd/gomux`):
   - Refuses inside a pane of the same server unless `--force` is given, as `new` does. Refuses when stdin or stdout isn't a terminal.
   - Dials without starting a server: "no server running on …" otherwise.
   - Sends `session.attach {name, cols, rows}`. The server then:
     1. finds the session by name, or without a name, the most recently used one: created, attached to or detached from last;
     2. sends `session.detached {name}` to each terminal still showing it, and detaches them (decision 2);
     3. resizes the pane to this terminal (clamped, as every size is);
     4. replies `{name}`, and attaches the connection, so the current screen follows the reply.
   - The client then runs the same attach loop as `gomux new` (`client.Attach`).
2. **Plain `gomux`:**
   - The same checks as `attach`, but it starts the server if none is running, as `new` does (CLAUDE.md §6.1).
   - It sends `session.new {name: "main", attach_existing: true, dir, cols, rows, env}` (decision 6).
   - The server attaches to `main` as in flow 1 if it exists, and otherwise creates it in the current directory.
   - The usage text moves to `gomux help`, `--help` and `-h`.
3. **Detaching with the prefix** (client, attach goroutine):
   - `` ` `` marks the prefix pending. `d` sends the event `client.detach`.
   - The server detaches the connection and sends `session.detached {name}` (decision 3).
   - The client's reader passes that on. `Attach` restores the terminal and returns "detached" with the name, and `gomux` prints `[detached (from session main)]` and exits with 0.
   - The connection closes. The server forgets the client, and the session runs on.
4. **`gomux detach`** (run inside a pane):
   - Dials the server named by `$GOMUX`, not the configured socket, since it must reach the server that owns the pane (decision 7).
   - Sends `session.detach {pane}` with `$GOMUX_PANE`.
   - The server finds the session holding that pane, and sends each attached terminal `session.detached` as in flow 3.
   - It replies with nothing. The command prints nothing and exits with 0, even when no terminal was attached.
5. **`gomux kill <name>`:**
   - Sends `session.kill {name}`. The server:
     1. notes the request as waiting for the session's end;
     2. starts `pane.Kill` on a goroutine it owns;
     3. carries on.
   - When the pane is done, its forwarder reports the end as today (`end`):
     - the session is removed;
     - its terminals get `session.closed` and print `[exited]`;
     - every waiting kill request gets its reply.
   - If that was the last session, the server stops as it does today, after queuing the replies.
   - The command returns on the reply, or when the connection closes: the server closes connections only after killing every pane (CLAUDE.md §6.3), so either way the programs are gone.
6. **`gomux rename <old> <new>`:**
   - Sends `session.rename {name, to}`.
   - The server checks that `old` exists, and that `new` isn't empty, passes `checkName`, and isn't taken. Renaming to the same name is allowed and does nothing.
   - Terminals showing the session have no status bar yet. They learn the new name only when they detach, since `session.detached` carries the current one.

**The prefix in detail** (client):
- **A key is the prefix** when its code is `` ` `` and it carries no modifier but Caps Lock or Num Lock. Alt+`` ` `` still goes to the program.
- **After the prefix:**
  - `d` detaches;
  - `` ` `` sends the backtick to the program, as typed;
  - `Esc` cancels;
  - any other key cancels and is dropped, as in tmux, so a mistyped command never types a stray letter into a program.
- **No timeout:** the prefix waits for its next key as long as it takes, as tmux's does.

### Error paths

| What fails | What the user sees | State left |
|---|---|---|
| No server (`attach`, `kill`, `rename`, `detach`) | `no server running on <path>`, exit 1 | none |
| `attach x` or `kill x`, and no session `x` | `gomux: failed: no session named "x"`, exit 1 | unchanged |
| `attach` with no name, and no sessions | `gomux: failed: no sessions`, exit 1 | unchanged |
| `rename` to a name in use, empty, too long, or with control characters | `gomux: failed: …` or `gomux: bad_request: …`, the same messages `new` gives | unchanged |
| `detach` outside a pane (`$GOMUX` or `$GOMUX_PANE` unset) | `detach works inside a gomux pane; elsewhere, press the prefix then d`, exit 1 | none |
| `detach` with a pane that has since closed | `gomux: failed: no pane <id>`, exit 1 | unchanged |
| `attach` or plain `gomux` inside a pane of the same server | the nesting error `new` gives today | none |
| The session ends while attached | `[exited]`, as today | session gone |
| The server dies while attached | `[server exited]`, as today | everything gone |
| The `kill` command is interrupted before its reply | nothing more | the kill completes anyway |
| Two `kill`s of one session | both wait, and both get the reply | one kill, one end |
| The shell exits by itself during a kill | the same end, and the replies | session gone |
| A detach crosses the session's end | `session.closed` or `session.detached`, whichever the server sent first | consistent either way |

### Shutdown and cleanup

- **Kill goroutines** belong to the server. A `sync.WaitGroup` tracks them, and shutdown waits for them, after killing every pane as it does today.
- **A detached client closes its own connection.** The server forgets it, as it does for any client that disconnects.
- **Waiting kill replies at shutdown:** queued before the outboxes close if the session ended first, otherwise the connection's close tells the command the same thing.

## What is needed

- **`internal/proto`:**

  | Message | Kind | Payload |
  |---|---|---|
  | `session.attach` | request | `SessionAttach{Name, Cols, Rows}`, reply `SessionAttachReply{Name}` |
  | `session.kill` | request | `SessionKill{Name}`, empty reply |
  | `session.rename` | request | `SessionRename{Name, To}`, empty reply |
  | `session.detach` | request | `SessionDetach{Pane}`, empty reply |
  | `client.detach` | event, client → server | none |
  | `session.detached` | event, server → client | `SessionDetached{Name}` |

  - `SessionNew` gains `AttachExisting bool`, optional and ignored by older servers.
  - The protocol stays version 1 (decision 5).
- **`internal/server`:**
  - `session` gains its pane's ID and when it was last used.
  - `handle` gains the four requests, and `event` gains `client.detach`.
  - Kill bookkeeping: the requests waiting per session, and a `WaitGroup` for kill goroutines.
  - A helper that detaches a client by sending `session.detached`.
- **`internal/client`:**
  - The attach loop gains the prefix state.
  - `Attach` gains a fourth ending, "detached", and returns the session's name with it.
- **`internal/config`:** `Prefix = '`'`, `KeyDetach = 'd'` and `DefaultSession = "main"`, beside `EscapeDelay`, until the config file (CLAUDE.md §4: defaults live there).
- **`cmd/gomux`:**
  - The commands `attach`, `detach`, `kill` and `rename`, and plain `gomux`.
  - The attach part of `new` (terminal checks, the nesting guard, the runtime settings, printing the ending) is shared, not copied.
  - The usage text gains the new commands.
- **Tests** (Test plan), **CLAUDE.md** (decision 8) and **README** (its checklist, progress bars, Phase 3 row, "Try it" and "Good to know").
- **Dependencies:** none.

## Design

**Decision 1: the backtick, alone, is the prefix.**
- The maintainer chose a single key over a combination on 2026-12-03, and accepted the backtick and the Neovim-style keys after it.
- Every terminal sends it, over SSH and inside tmux too, unshifted on US and UK layouts, and it's rare in commands today.
- ⌘ was considered and rejected: Terminal.app, iTerm2, tmux and SSH never pass it to programs, ⌘ with a letter belongs to the terminal app, and Linux desktops take Super.
- **Also rejected: matching the key by position** (the kitty protocol's base key), so the key left of `1` would be the prefix on every layout. On a French Mac that key types `@`, which the prefix would swallow.

**Decision 2: attaching takes the session over** (Open questions, 2).
- Two terminals of different sizes would fight over the pane's size until phase 5 decides how to share it.
- tmux users get the same with `tmux attach -d`, the usual way to pick a session up from another machine.
- The server already keeps a set of clients per session, so phase 5 only has to drop the take-over.
- **Rejected for now: sharing.** Both terminals would see the session, the last resize would win, and the other terminal would show a clipped or partly blank screen.

**Decision 3: every detach goes through the server,** as one event, `session.detached {name}`, whether it comes from the key, `gomux detach`, or a take-over.
- The message names the session's current name, even after a rename.
- A client never closes while the server still counts it as attached.
- **Rejected: the client simply closing its connection on `` ` `` `d`.** It's one message fewer, but the name could be stale, and the CLI and the take-over need the event anyway.

**Decision 4: `kill` answers when the programs are gone,** like `kill-server`, so a script can rely on it. The loop never waits: `Kill` runs on a goroutine, and the session's normal end path sends the replies. A pane that ignores SIGHUP holds a kill for its 2 s grace, but never the server.

**Decision 5: no protocol version bump.**
- The new requests, events and field are additions (CLAUDE.md §6.8).
- An older server answers the new requests with `unknown_type`, which the client prints. An older client ignores `session.detached`.
- That only matters for a client older than its server, which can't happen while the server is started by the same binary. A bump would make everyone run `kill-server`, ending their sessions, for nothing.

**Decision 6: plain `gomux` is `session.new` with `attach_existing`,** like tmux's `new-session -A`.
- One request is atomic in the event loop: two `gomux` at once give one `main`, with no retry logic in the client.
- **Rejected:**
  - attaching first and creating on "not found": it needs a retry when two clients race;
  - a `create` part inside `session.attach`: it would copy `session.new`'s payload.

**Decision 7: `gomux detach` reaches the server through `$GOMUX`.**
- A pane's `GOMUX` names its server's socket (item 009), which may differ from the socket this shell would choose. A pane of a server started with `GOMUX_SOCKET` is the case.
- The pane ID in `$GOMUX_PANE` then picks the session.

**Decision 8: CLAUDE.md records the 2026-12-03 decisions:**

| Section | Change |
|---|---|
| §1 | Mouse and keyboard as equals; the gap note about non-US keyboards and the prefix. |
| §2 | Item 015. Next: the terminal-colors item, then phase 4. The client renderer without cell grids is dropped, by the maintainer's choice of features first. |
| §5 | `gomux [attach [name]]`, `detach`, `kill`, `rename` as built; the which-key popup and the help screen wanted, their timing left to phase 4's brief. |
| §6.3 | Kill goroutines owned by the server. |
| §6.7 | The prefix in the client. The renderer `shortcut:` note and §8's "under 10 MB is the next item's goal" lose "next". |
| §6.8 | The new messages. |
| §6.9 | The backtick prefix, the approved key table in the sample config, and the config file as plain TOML: `[section]` headers and `key = value` lines, like Ghostty's file. |
| §9 | Phase 3 done. |
| §11 | Decision 1 resolved. |

The site's pages follow in `gomux-frontend` once this merges (`handoff-config-docs.md`).

## Security

- **The socket** (CLAUDE.md §13). The four requests and two events arrive only after the peer-UID check and the handshake, so only you can send them.
  - Names go through `checkName` (at most 256 bytes, no control characters), and a new name must not be empty.
  - Sizes are clamped, as for `new`. A pane ID is only looked up.
  - A malformed payload gets `bad_request`.
  - Killing or detaching your own sessions gives a client nothing it doesn't already have: `kill-server` ends everything.
- **Text reaching your terminal:** session names in `[detached (from session …)]` and in errors go through `client.Printable`, as `ls` does.
- **Pane input:** the prefix only holds back keys. Pastes are never intercepted. No path from pane output to input is added.
- **Signals:** `kill` uses `term.Kill` with its existing guards: process-group IDs above 1, and only live groups (CLAUDE.md §6.6).
- **Logs:** session names and request types, as today. Never keys, pane output or the environment.
- `/security-review` runs before the PR, since the socket gains requests.

## Test plan

**Unit, server** (`internal/server/session_test.go`):
- Attaching shows the session as it is: `echo` a marker, disconnect, attach on a new connection. The first screen has the marker, and input reaches the shell.
- Attaching resizes the pane to the new terminal.
- Attaching takes over: the first connection gets `session.detached {name}` and no more screens.
- Attaching without a name picks the most recently used session.
- Attach errors: an unknown name, no sessions, a bad payload.
- `attach_existing` attaches when the session exists and creates it otherwise. Two at once give one session.
- `client.detach` gives `session.detached`. The session lives on, and `ls` shows it unattached.
- `session.detach {pane}` detaches every terminal of that session; an unknown pane is an error.
- Kill:
  - it replies only after the shell's process group is gone (`kill(-pgid, 0)` is `ESRCH`);
  - attached terminals get `session.closed`, and other sessions are untouched;
  - killing the last session replies, then stops the server;
  - two kills of one session both get the reply;
  - while a session that ignores SIGHUP is dying, `session.list` on another connection still answers at once.
- Rename: it works, and the new name attaches; the old name is then unknown; a taken, empty, too-long or control-character name is refused.

**Unit, client** (`internal/client/ui_test.go`, on a real PTY as in item 014):
- `` ` `` `d` sends `client.detach`. On `session.detached`, `Attach` restores the terminal and returns "detached" with the name.
- The prefix, as a table:

  | Typed | Sent to the server |
  |---|---|
  | `` ` `` `` ` `` | one backtick key |
  | `` ` `` `Esc`, then `a` | only `a` |
  | `` ` `` `x` | nothing |
  | Alt+`` ` `` | that key |
  | `` ` `` with Caps Lock on | the prefix, so nothing |
  | a paste holding backticks | the paste, unchanged |

**End to end** (`cmd/gomux`, the real binary in outer PTYs, as `new_test.go` does):
- **The phase's exit criterion:**
  1. `gomux new` runs a script printing a marker, then a counter.
  2. The outer PTY is closed, which kills the client as closing a window does.
  3. `gomux ls` shows the session unattached.
  4. `gomux attach` in a new outer PTY shows the marker, and the counter still moving.
- Plain `gomux` creates `main`, then reattaches it after a detach.
- `` ` `` `d` prints `[detached (from session main)]`, exits with 0, and gives the terminal back.
- `gomux detach` inside a pane detaches the terminal showing it.
- A second `gomux attach` moves the session, and the first terminal prints the detach message.
- `kill` and `rename` through the CLI, checked with `ls`.
- The nesting guard on `attach` and plain `gomux`. `attach`, `kill`, `rename` and `detach` without a server or outside a pane.
- `TestEndToEnd`'s check that plain `gomux` prints the usage (exit 2) changes: without a terminal, it now says it needs one. `gomux help` prints the usage.

**The rest:**
- `go test -race ./...`;
- `-count=5` and a run under CPU load for `internal/server`, `internal/client` and `cmd/gomux`;
- gofmt, vet (also `GOOS=linux`), staticcheck, govulncheck;
- every commit passing alone, and test names compared before and after.

**By hand,** in a private tmux and by you in Ghostty:
- nvim open, detach, attach: the screen is intact and nvim redraws at the new size;
- a backtick in nvim (pressed twice);
- attaching from a second terminal moves the session.

## Done when

- [x] `gomux`, `attach`, `detach`, `kill` and `rename` work as described, and the backtick then `d` detaches
- [x] Phase 3's exit criterion passes as an end-to-end test (`TestSessionOutlivesItsTerminal`)
- [x] Item 012's end-to-end tests pass, apart from the usage check named in the test plan
- [x] CLAUDE.md updated (decision 8), and the README's checklist, progress and Phase 3 row
- [x] `go test -race ./...` and `govulncheck ./...` pass; `/security-review` and `/code-review` findings fixed or rejected with a reason here
- [x] CI green; merged with Rebase and merge

## Open questions

1. **`S` and `R` inside gomux: now or in phase 4?**
   - Recommended: phase 4, with the which-key popup, which brings drawing over the pane. A session list and a name prompt would otherwise be built twice.
   - Until then: detach, then `gomux attach other` or `gomux rename`.
2. **Attaching to a session another terminal shows: take it over, or share it?**
   - Recommended: take it over (decision 2). The other terminal prints `[detached (from session main)]`.
   - Sharing comes with phase 5's size policy.

## Notes after implementation

Deviations from this brief, and why.

**Small changes made while building it:**
- **One payload type for a name.** `session.kill` and `session.detached` both carry `SessionName {name}`. The attach reply reuses `SessionNewReply {name}`, so `show` in `cmd/gomux` treats `new` and `attach` alike.
- **`gomux detach` outside a pane** says "detach works inside a gomux pane: GOMUX and GOMUX_PANE aren't set". A `GOMUX_PANE` that isn't a number gets its own error.
- **Plain `gomux` takes no flags,** so its nesting error suggests `gomux attach --force main` instead of `--force`.
- **`gomux help`** (and `--help`, `-h`) prints the usage on stdout and exits 0.
- **Test names.** `TestNewRefusesToNestInTheSameServer` became `TestRefusesToNestInTheSameServer`, since it now covers `attach` and plain `gomux` too. The end-to-end take-over test is `TestAttachFromASecondTerminalMovesTheSession`, so it doesn't share the server test's name. No other test disappeared: 133 tests before, 153 after.
- **The race detector's exit sleep.** A `-race` binary that exits with 0 sleeps 1 s (`GORACE=atexit_sleep_ms`), which is why each successful CLI call in the `cmd/gomux` tests takes a second. Left as is: the sleep is there so races on other goroutines get reported.

**Security review** (`/security-review`): no findings. Checked: the new requests arrive only after the peer-UID check, names pass `checkName` and are printed through `Printable`, `kill` keeps `Term.Kill`'s guards, `gomux detach` checks the server's UID like every client, and the prefix never inspects pastes or pane output.

**Code review** (`/code-review high`), ten findings:

| # | Finding | Outcome |
|---|---|---|
| 1 | `kill` replied once the shell ended, while `Term.Kill` could still be waiting up to 2 s for group members that ignore SIGHUP. | Fixed: the reply waits for both the session's end and `Kill`'s return, and the server stops with its last session only after every kill returned. `TestKillWaitsForTheWholeProcessGroup` (a job in the shell's group that ignores SIGHUP) failed before. |
| 2 | On non-Latin layouts the prefix can't be reached: on Russian, the backtick key types ё. Suggested: match the key's base (US) code when the character isn't ASCII. | Rejected for now: ё is a letter, and matching it would swallow it, so typing ё would take two presses as the backtick does. Decision 1 already rejected matching by position, and Russian developers switch to the Latin layout for every shell command anyway. Recorded as a gap in CLAUDE.md §1, for the maintainer to decide when the config file can change the prefix (Phase 6). |
| 3 | A paste after the prefix left it pending, so a later `d` detached. | Fixed: a paste cancels the prefix and is pasted. A new case in `TestPrefixKey` failed before. |
| 4 | CLAUDE.md §6.3 still said `Kill` runs only at shutdown. | Fixed. |
| 5 | CLAUDE.md §6.6 and §11 still described several clients sharing a session's size. | Fixed: one client per session until Phase 5, and §11's decision 3 waits for it. |
| 6 | Two server tests called `t.Fatal` from goroutines. | Fixed: `attached.try` returns errors, and the test goroutine checks them. |
| 7 | The usage text copied "main", the backtick and `d` instead of using `internal/config`. | Fixed: built from `config.DefaultSession`, `config.Prefix` and `config.KeyDetach`. |
| 8 | Plain `gomux`'s nesting error suggested `gomux new --force`, which creates another session. | Fixed: it suggests `gomux attach --force main`, checked in `TestRefusesToNestInTheSameServer`. |
| 9 | A `session.detached` without a name printed `[detached (from session )]`. | Fixed: it prints `[detached]`. A new case in `TestEndedMessages` failed before. |
| 10 | A terminal could attach to a session being killed, and plain `gomux` could pick a dying `main`. | Fixed: attaching to it fails with "is being killed", and attaching without a name skips it. Checked in `TestKillHoldsOnlyItsCaller`, which failed before. |

**Verification:**
- `go test -race ./...`, also `-count=5` for `internal/server`, `internal/client` and `cmd/gomux`, and `-count=3` under CPU load (12 `yes` processes).
- gofmt, `go vet` (also `GOOS=linux`), staticcheck v0.8.2, govulncheck v1.9.0: clean. Each commit built and passed its package's tests on its own.
- Mutation checks, each failing its test:
  - skipping the take-over;
  - replying to `kill` at once;
  - ignoring `session.detach`;
  - dropping the prefix's `d`;
  - not masking lock keys;
  - treating "detached" as a failure in `cmd/gomux`.
- **By hand, in a private tmux** (100–120 columns), with the user's nvim:
  - `` ` `` twice typed one backtick into nvim;
  - `` ` `` `d` printed `[detached (from session ed)]`;
  - `gomux attach ed` in a 100×30 window showed the buffer, with nvim's status line redrawn at the new width;
  - `gomux attach` from a second window took the session, and the first printed `[detached (from session ed)]`;
  - `gomux kill ed` returned 0, and the attached window printed `[exited]`.
- **Not done by hand:** the maintainer's check in Ghostty.
