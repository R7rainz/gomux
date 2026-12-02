# 013 — Typed characters made of several code points

Status: Done

Approved 2026-12-02 ("ok then lets go with the fixes", in reply to the request for approval).

**What:** characters made of several Unicode code points reach the program in a pane when typed. Examples: ❤️ (U+2764 plus the emoji variation selector), 👍🏽 (skin tone), 🇮🇳 (flag), 👨‍👩‍👧 (joined family), and input-method commits of the same kind. Today they arrive as nothing.

**Why:** found while testing item 012 by hand. The emoji picker's ❤️, typed into `od` through gomux, delivered no bytes, where bare tmux delivered its six.
- The client's terminal library reports such a character as one key with the code `KeyExtended` (ultraviolet's "a key event with several runes") and the text.
- `legacyKey` in `internal/term/keys.go` treats every code from `KeyExtended` up as a key legacy terminals lack, and sends nothing.
- Single code points (é, 日本語, 👍) and pastes were never affected.

**Fix:**
- In `legacyKey`, a `KeyExtended` key with text sends its text. If a client sends it with Alt and the text, an ESC goes before it, as xterm does for Alt+character.
  - Real clients never send that combination (see the notes): ultraviolet's decoder clears the text of any key it marks as Alt.
- Ctrl and Shift change nothing for it: legacy terminals have no control code for such text, and Shift is already in it.
- A `KeyExtended` key without text still sends nothing.

**Tests** (`internal/term/keys_test.go`, `TestKeysTypeWhatXtermSends`):
- ❤️, 👍🏽, 🇮🇳 and 👨‍👩‍👧 as `KeyExtended` with text type their exact bytes.
- With Alt, they get an ESC in front.
- `KeyExtended` without text types nothing.
- Regression proof: the cases fail without the fix. Checked end to end through `gomux new` (the branch's build), running inside a private tmux, with the same `od` test.

**Security:** none new. The text comes from the user's own client over the peer-checked socket, and becomes input to their own pane, exactly as typing it does. That is the same trust as every other key event. No pane output and no other user is involved. Pastes keep their own path (`Pane.Paste`, which strips controls).

**Notes after implementation:**
- **End to end,** through the branch's `gomux new` inside a private tmux, typed into `od`:
  - é, 👍, ❤️ (`e2 9d a4 ef b8 8f`), 👍🏽, 🇮🇳 and 👨‍👩‍👧 all arrived byte for byte.
  - Before the fix, the last four arrived as nothing.
- **A limit found at code review, upstream:** when ESC and such a character arrive in the same read, both are lost. That happens with Alt+👍🏽, or with Escape followed within the escape delay by an emoji, on a terminal without the kitty protocol.
  - Ultraviolet's decoder (`decoder.go`, the Alt branch) marks the key as Alt and clears its text. For these characters the text is all there is, so neither the client nor the server can recover it.
  - Measured: ESC+👍🏽 in one write delivered only the newline; ESC+é delivered `1b c3 a9`; Escape, a pause, then 👍🏽 delivered everything.
  - With the kitty protocol (Ghostty and others) Escape arrives as its own sequence, so this doesn't happen.
  - Recorded in CLAUDE.md §1 and §6.7, and pinned by a test ("alt without the text, as decoded").
- **The short form of the brief:** CLAUDE.md §12 allows it for fixes with no new behavior. This one makes typing these characters do what typing every other character already did, and touches no boundary. It was approved in this form.
- **`/code-review`** (high): 5 findings.
  - **Fixed:**
    - The Alt case doesn't happen end to end. The brief no longer claims it, the decoded event is tested, and the limit is recorded.
    - The tests lacked the event real clients send. Added.
    - CLAUDE.md §2 didn't list this item. Added.
    - The end-to-end note didn't say it went through gomux. Clarified.
  - **Answered:** the short form, above.
- **Merged** with Rebase and merge as PR #10, on 2026-12-02, with CI green on ubuntu and macOS.
