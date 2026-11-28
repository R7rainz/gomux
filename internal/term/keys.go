package term

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/vt"

	"github.com/R7rainz/gomux/internal/proto"
)

// sendKey types k into e, as a legacy terminal (xterm) would send it.
func sendKey(e *vt.Emulator, k proto.Key) {
	key, seq := legacyKey(k)
	if seq != "" || key == (vt.KeyPressEvent{}) {
		e.SendText(seq) // for no key, an empty write: harmless, and still one write per key
	} else {
		e.SendKey(key)
	}
}

// legacyKey reduces k to what xterm sends for it: either a key x/vt can
// encode (which honors the program's modes), or the bytes themselves, or
// neither for a key legacy terminals don't have, such as F13. (x/vt would
// type U+FFFD for those: it falls back to string(code).)
//
// x/vt v0.1.0 encodes keys the legacy way only and sends nothing for a
// combination it has no case for. Clients report many such combinations as
// distinct keys (Bubble Tea turns on key disambiguation in the outer
// terminal): shift+enter, ctrl+shift+a, and every modified arrow, editing and
// function key, so ctrl+left would do nothing in a shell.
func legacyKey(k proto.Key) (key vt.KeyPressEvent, seq string) {
	code, text := k.Code, k.Text
	mod := uv.KeyMod(k.Mod) & (uv.ModShift | uv.ModAlt | uv.ModCtrl) // the only ones legacy terminals send
	alt := mod & uv.ModAlt
	if c, ok := keypadKeys[code]; ok {
		code = c
	}

	if final, ok := xtermKeys[code]; ok && mod != 0 {
		m := strconv.Itoa(1 + int(mod)) // xterm's parameter: 1 + shift(1) + alt(2) + ctrl(4), the same bits as uv's
		if final[0] > '9' {
			return key, "\x1b[1;" + m + final
		}
		return key, "\x1b[" + final + ";" + m + "~"
	}
	switch {
	case code == vt.KeyTab && mod&uv.ModShift != 0:
		mod = uv.ModShift | alt // back-tab, with or without ctrl
	case code == vt.KeyBackspace && mod&uv.ModCtrl != 0:
		code, text, mod = 'h', "", uv.ModCtrl|alt // ^H, as most terminals send
	case code >= uv.KeyExtended:
		if _, ok := xtermKeys[code]; !ok && !slices.Contains(vtKeypad, code) {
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
		if c := unicode.ToLower(code); c >= 'a' && c <= 'z' || strings.ContainsRune(`[\]^_ `, c) {
			code, text, mod = c, "", uv.ModCtrl|alt // x/vt's control codes; shift doesn't change them
		} else {
			mod &^= uv.ModCtrl // no control code: the plain key
		}
	}
	if mod&uv.ModShift != 0 && unicode.IsPrint(code) {
		if text == "" {
			text = string(unicode.ToUpper(code)) // shift+alt+a arrives without text
		}
		mod &^= uv.ModShift
	}
	return vt.KeyPressEvent{Code: code, Text: text, Mod: mod}, ""
}

// xtermKeys are the keys x/vt encodes only unmodified. With modifiers xterm
// sends CSI 1 ; m <letter>, or CSI <number> ; m ~.
var xtermKeys = map[rune]string{
	vt.KeyUp: "A", vt.KeyDown: "B", vt.KeyRight: "C", vt.KeyLeft: "D",
	vt.KeyHome: "H", vt.KeyEnd: "F",
	vt.KeyInsert: "2", vt.KeyDelete: "3", vt.KeyPgUp: "5", vt.KeyPgDown: "6",
	vt.KeyF1: "P", vt.KeyF2: "Q", vt.KeyF3: "R", vt.KeyF4: "S",
	vt.KeyF5: "15", vt.KeyF6: "17", vt.KeyF7: "18", vt.KeyF8: "19",
	vt.KeyF9: "20", vt.KeyF10: "21", vt.KeyF11: "23", vt.KeyF12: "24",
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
