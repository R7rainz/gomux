# 013 — Typed characters made of several code points

Status: Approved

Approved 2026-12-02 ("ok then lets go with the fixes", in reply to the request for approval).

**What:** characters made of several Unicode code points reach the program in a pane when typed. Examples: ❤️ (U+2764 plus the emoji variation selector), 👍🏽 (skin tone), 🇮🇳 (flag), 👨‍👩‍👧 (joined family), and input-method commits of the same kind. Today they arrive as nothing.

**Why:** found while testing item 012 by hand. The emoji picker's ❤️, typed into `od` through gomux, delivered no bytes, where bare tmux delivered its six.
- The client's terminal library reports such a character as one key with the code `KeyExtended` (ultraviolet's "a key event with several runes") and the text.
- `legacyKey` in `internal/term/keys.go` treats every code from `KeyExtended` up as a key legacy terminals lack, and sends nothing.
- Single code points (é, 日本語, 👍) and pastes were never affected.

**Fix:**
- In `legacyKey`, a `KeyExtended` key with text sends its text. With Alt, an ESC goes before it, as xterm does for Alt+character.
- Ctrl and Shift change nothing for it: legacy terminals have no control code for such text, and Shift is already in it.
- A `KeyExtended` key without text still sends nothing.

**Tests** (`internal/term/keys_test.go`, `TestKeysTypeWhatXtermSends`):
- ❤️, 👍🏽, 🇮🇳 and 👨‍👩‍👧 as `KeyExtended` with text type their exact bytes.
- With Alt, they get an ESC in front.
- `KeyExtended` without text types nothing.
- Regression proof: the cases fail without the fix. Checked end to end again with the same `od` test, by hand in tmux.

**Security:** none new. The text comes from the user's own client over the peer-checked socket, and becomes input to their own pane, exactly as typing it does. That is the same trust as every other key event. No pane output and no other user is involved. Pastes keep their own path (`Pane.Paste`, which strips controls).
