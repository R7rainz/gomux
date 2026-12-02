package term

import (
	"slices"
	"strings"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/vt"

	"github.com/R7rainz/gomux/internal/proto"
)

// sendKey types k into e, as a legacy terminal (xterm) would send it.
func sendKey(e *vt.Emulator, k proto.Key) {
	switch key, seq := legacyKey(k); {
	case seq != "":
		e.SendText(seq)
	case key != (vt.KeyPressEvent{}):
		e.SendKey(key)
	}
}

// legacyKey reduces k to what xterm sends for it: either a key x/vt can
// encode (which honors the program's modes), or the bytes themselves, or
// neither for a key legacy terminals don't have, such as F13. (x/vt would
// type U+FFFD for those: it falls back to string(code).)
//
// Clients report combinations such as shift+tab, alt+ctrl+backspace and
// ctrl+2 as distinct keys (Bubble Tea turns on key disambiguation in the
// outer terminal). x/vt v0.1.1 encodes modified cursor, editing and function
// keys in xterm's CSI 1;m form, shift+enter and ctrl+shift+letter, but
// otherwise only the legacy way: it sends nothing, or the wrong thing, for
// the other combinations.
func legacyKey(k proto.Key) (key vt.KeyPressEvent, seq string) {
	code, text := k.Code, k.Text
	mod := uv.KeyMod(k.Mod) & (uv.ModShift | uv.ModAlt | uv.ModCtrl) // the only ones legacy terminals send
	alt := mod & uv.ModAlt
	if code == uv.KeyExtended { // a character of several code points, e.g. 👍🏽: it types its text
		if text != "" && alt != 0 {
			return key, "\x1b" + text
		}
		return key, text // no control code exists for it, and shift is in the text
	}
	if c, ok := keypadKeys[code]; ok {
		code = c
	}
	// A non-ASCII key with no control code of its own uses its US-layout key:
	// ctrl+С sends ^C. ASCII keys keep their own meaning on any layout, as in
	// kitty: AZERTY's ' sits where 4 is, and ctrl+4 would be ^\ (SIGQUIT).
	if mod&uv.ModCtrl != 0 && code >= 0x80 && k.Base != 0 && !hasCtrlCode(code) && hasCtrlCode(k.Base) {
		code = k.Base
	}

	if slices.Contains(xtermKeys, code) && mod != 0 {
		return vt.KeyPressEvent{Code: code, Mod: mod}, "" // x/vt sends xterm's CSI 1;m form
	}
	switch {
	case code == vt.KeyTab && mod&uv.ModShift != 0:
		mod = uv.ModShift | alt // back-tab, with or without ctrl
	case code == vt.KeyBackspace && mod&uv.ModCtrl != 0:
		code, text, mod = 'h', "", uv.ModCtrl|alt // ^H, as most terminals send
	case code >= uv.KeyExtended:
		if !slices.Contains(xtermKeys, code) && !slices.Contains(vtKeypad, code) {
			return key, "" // no legacy encoding
		}
		mod = alt
	case code == vt.KeyEnter || code == vt.KeyTab || code == vt.KeyBackspace || code == vt.KeyEscape:
		mod = alt
	case mod&uv.ModCtrl != 0:
		if s, ok := ctrlKeys[code]; ok {
			if alt != 0 {
				s = "\x1b" + s
			}
			return key, s
		}
		if c := unicode.ToLower(code); hasCtrlCode(c) {
			code, text, mod = c, "", uv.ModCtrl|alt // x/vt's control codes; shift doesn't change them
		} else {
			mod &^= uv.ModCtrl // no control code: the plain key
		}
	}
	if mod&uv.ModShift != 0 && unicode.IsPrint(code) {
		if text == "" { // shift+alt+a arrives without text
			text = string(unicode.ToUpper(code))
			if k.Shifted != 0 {
				text = string(k.Shifted) // shift+1 is '!' on this layout
			}
		}
		mod &^= uv.ModShift
	}
	return vt.KeyPressEvent{Code: code, Text: text, Mod: mod}, ""
}

// hasCtrlCode reports whether ctrl with c sends a control code: letters,
// [\]^_ and space, and the digits and / in ctrlKeys.
func hasCtrlCode(c rune) bool {
	_, ok := ctrlKeys[c]
	c = unicode.ToLower(c)
	return ok || c >= 'a' && c <= 'z' || strings.ContainsRune(`[\]^_ `, c)
}

// xtermKeys are the cursor, editing and function keys legacy terminals have.
// x/vt encodes them, with modifiers too.
var xtermKeys = []rune{
	vt.KeyUp, vt.KeyDown, vt.KeyRight, vt.KeyLeft, vt.KeyHome, vt.KeyEnd,
	vt.KeyInsert, vt.KeyDelete, vt.KeyPgUp, vt.KeyPgDown,
	vt.KeyF1, vt.KeyF2, vt.KeyF3, vt.KeyF4, vt.KeyF5, vt.KeyF6,
	vt.KeyF7, vt.KeyF8, vt.KeyF9, vt.KeyF10, vt.KeyF11, vt.KeyF12,
}

// keypadKeys are numpad keys x/vt has no case for (clients report them under
// key disambiguation, with Num Lock off), as the keys they stand for.
var keypadKeys = map[rune]rune{
	vt.KeyKpUp: vt.KeyUp, vt.KeyKpDown: vt.KeyDown, vt.KeyKpLeft: vt.KeyLeft, vt.KeyKpRight: vt.KeyRight,
	vt.KeyKpHome: vt.KeyHome, vt.KeyKpEnd: vt.KeyEnd, vt.KeyKpPgUp: vt.KeyPgUp, vt.KeyKpPgDown: vt.KeyPgDown,
	vt.KeyKpInsert: vt.KeyInsert, vt.KeyKpDelete: vt.KeyDelete,
	vt.KeyKpDivide: '/', vt.KeyKpSep: ',',
}

// vtKeypad are the keypad keys x/vt encodes (unmodified only).
var vtKeypad = []rune{
	vt.KeyKp0, vt.KeyKp1, vt.KeyKp2, vt.KeyKp3, vt.KeyKp4, vt.KeyKp5, vt.KeyKp6, vt.KeyKp7, vt.KeyKp8, vt.KeyKp9,
	vt.KeyKpEnter, vt.KeyKpEqual, vt.KeyKpMultiply, vt.KeyKpPlus, vt.KeyKpComma, vt.KeyKpMinus, vt.KeyKpDecimal,
}

// ctrlKeys are xterm's control codes for ctrl with keys other than letters
// and [\]^_ space, which x/vt has no case for.
var ctrlKeys = map[rune]string{
	'2': "\x00", '3': "\x1b", '4': "\x1c", '5': "\x1d", '6': "\x1e", '7': "\x1f", '8': "\x7f",
	'/': "\x1f",
}
