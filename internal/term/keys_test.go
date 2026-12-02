package term

import (
	"bytes"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/vt"

	"github.com/R7rainz/gomux/internal/proto"
)

// keyboard types keys into an emulator with no program behind it and returns
// the bytes each one produces.
type keyboard struct{ e *vt.Emulator }

func newKeyboard() keyboard { return keyboard{vt.NewEmulator(80, 24)} }

func (kb keyboard) typed(k proto.Key) string {
	const end = "\xff" // never in UTF-8, so never part of what a key types
	done := make(chan struct{})
	go func() { sendKey(kb.e, k); kb.e.SendText(end); close(done) }()
	var out []byte
	buf := make([]byte, 64)
	for !bytes.HasSuffix(out, []byte(end)) {
		n, err := kb.e.Read(buf)
		out = append(out, buf[:n]...)
		if err != nil {
			break // the marker won't come; the caller's comparison fails instead
		}
	}
	<-done
	return strings.TrimSuffix(string(out), end)
}

// clientKey is k as a client reports it with key disambiguation on: text only
// for printable keys pressed alone or with shift.
func clientKey(code rune, mod uv.KeyMod) proto.Key {
	k := proto.Key{Code: code, Mod: uint16(mod)}
	if unicode.IsPrint(code) && mod&^uv.ModShift == 0 {
		k.Text = string(code)
		if mod == uv.ModShift {
			k.Text = string(unicode.ToUpper(code))
		}
	}
	return k
}

// x/vt sends nothing for combinations it has no case for, such as ctrl+2 or
// shift+escape, and U+FFFD for keys it doesn't know (see legacyKey). Every
// common key must type something real with every combination of shift, ctrl
// and alt.
func TestEveryKeyCombinationTypesSomething(t *testing.T) {
	var codes []rune
	for _, r := range "abcdefghijklmnopqrstuvwxyz0123456789`-=[]\\;',./ " {
		codes = append(codes, r)
	}
	codes = append(codes, vt.KeyEnter, vt.KeyTab, vt.KeyBackspace, vt.KeyEscape,
		vt.KeyUp, vt.KeyDown, vt.KeyLeft, vt.KeyRight,
		vt.KeyHome, vt.KeyEnd, vt.KeyPgUp, vt.KeyPgDown, vt.KeyInsert, vt.KeyDelete,
		vt.KeyKpUp, vt.KeyKpDown, vt.KeyKpLeft, vt.KeyKpRight, vt.KeyKpHome, vt.KeyKpEnd,
		vt.KeyKpPgUp, vt.KeyKpPgDown, vt.KeyKpInsert, vt.KeyKpDelete, vt.KeyKpDivide)
	for f := vt.KeyF1; f <= vt.KeyF12; f++ {
		codes = append(codes, f)
	}
	kb := newKeyboard()
	for _, code := range codes {
		for mod := range uv.KeyMod(8) { // every combination of shift(1), alt(2) and ctrl(4)
			k := clientKey(code, mod)
			if got := kb.typed(k); got == "" || strings.ContainsRune(got, utf8.RuneError) {
				t.Errorf("%v types %q", uv.Key{Code: k.Code, Text: k.Text, Mod: mod}, got)
			}
		}
	}
}

func TestKeysTypeWhatXtermSends(t *testing.T) {
	const (
		shift = uint16(uv.ModShift)
		alt   = uint16(uv.ModAlt)
		ctrl  = uint16(uv.ModCtrl)
	)
	cases := []struct {
		name string
		key  proto.Key
		want string
	}{
		{"up", proto.Key{Code: vt.KeyUp}, "\x1b[A"},
		{"shift+enter", proto.Key{Code: vt.KeyEnter, Mod: shift}, "\r"},
		{"ctrl+enter", proto.Key{Code: vt.KeyEnter, Mod: ctrl}, "\r"},
		{"alt+enter", proto.Key{Code: vt.KeyEnter, Mod: alt}, "\x1b\r"},
		{"shift+a", proto.Key{Code: 'a', Text: "A", Mod: shift}, "A"},
		{"ctrl+shift+a", proto.Key{Code: 'a', Mod: ctrl | shift}, "\x01"},
		{"alt+shift+a without text", proto.Key{Code: 'a', Mod: alt | shift}, "\x1bA"},
		{"ctrl+space", proto.Key{Code: vt.KeySpace, Mod: ctrl}, "\x00"},
		{"ctrl+backspace", proto.Key{Code: vt.KeyBackspace, Mod: ctrl}, "\x08"},
		{"alt+backspace", proto.Key{Code: vt.KeyBackspace, Mod: alt}, "\x1b\x7f"},
		{"shift+tab", proto.Key{Code: vt.KeyTab, Mod: shift}, "\x1b[Z"},
		{"ctrl+shift+tab", proto.Key{Code: vt.KeyTab, Mod: ctrl | shift}, "\x1b[Z"},
		{"ctrl+left", proto.Key{Code: vt.KeyLeft, Mod: ctrl}, "\x1b[1;5D"},
		{"shift+up", proto.Key{Code: vt.KeyUp, Mod: shift}, "\x1b[1;2A"},
		{"ctrl+alt+shift+end", proto.Key{Code: vt.KeyEnd, Mod: ctrl | alt | shift}, "\x1b[1;8F"},
		{"alt+delete", proto.Key{Code: vt.KeyDelete, Mod: alt}, "\x1b[3;3~"},
		{"shift+f1", proto.Key{Code: vt.KeyF1, Mod: shift}, "\x1b[1;2P"},
		{"ctrl+f5", proto.Key{Code: vt.KeyF5, Mod: ctrl}, "\x1b[15;5~"},
		{"ctrl+slash", proto.Key{Code: '/', Mod: ctrl}, "\x1f"},
		{"ctrl+alt+2", proto.Key{Code: '2', Mod: ctrl | alt}, "\x1b\x00"},
		{"ctrl+1 has no control code", proto.Key{Code: '1', Mod: ctrl}, "1"},
		{"lock keys are ignored", proto.Key{Code: 'a', Text: "a", Mod: uint16(uv.ModCapsLock | uv.ModNumLock)}, "a"},
		{"ctrl+a with num lock", proto.Key{Code: 'a', Mod: ctrl | uint16(uv.ModNumLock)}, "\x01"},
		{"numpad left", proto.Key{Code: vt.KeyKpLeft}, "\x1b[D"},
		{"ctrl+numpad left", proto.Key{Code: vt.KeyKpLeft, Mod: ctrl}, "\x1b[1;5D"},
		{"numpad divide", proto.Key{Code: vt.KeyKpDivide}, "/"},
		{"ctrl+russian es with base c", proto.Key{Code: 'с', Mod: ctrl, Base: 'c'}, "\x03"},
		{"ctrl+russian es without base", proto.Key{Code: 'с', Mod: ctrl}, "с"},
		{"ctrl+a on azerty keeps the layout's a", proto.Key{Code: 'a', Mod: ctrl, Base: 'q'}, "\x01"},
		{"ctrl+shift+russian es with base c", proto.Key{Code: 'с', Mod: ctrl | shift, Base: 'c'}, "\x03"},
		{"alt+shift+1 with shifted", proto.Key{Code: '1', Mod: alt | shift, Shifted: '!'}, "\x1b!"},
		// ASCII keys keep their own meaning on any layout: on AZERTY, ' sits
		// where 4 is on US, and ctrl+4 would be ^\ (SIGQUIT).
		{"ctrl+apostrophe on azerty stays itself", proto.Key{Code: '\'', Mod: ctrl, Base: '4'}, "'"},
		{"ctrl+russian ha with base [ sends esc", proto.Key{Code: 'х', Mod: ctrl, Base: '['}, "\x1b"},
		// A character of several code points arrives as one key with the code
		// KeyExtended and its text (an emoji with a modifier, a flag, a joined
		// family, the emoji form of ❤): it types its text.
		{"heart with emoji selector", proto.Key{Code: uv.KeyExtended, Text: "❤️"}, "❤️"},
		{"thumbs up with skin tone", proto.Key{Code: uv.KeyExtended, Text: "👍🏽"}, "👍🏽"},
		{"flag", proto.Key{Code: uv.KeyExtended, Text: "🇮🇳"}, "🇮🇳"},
		{"joined family", proto.Key{Code: uv.KeyExtended, Text: "👨‍👩‍👧"}, "👨‍👩‍👧"},
		{"alt with the text (as the protocol allows)", proto.Key{Code: uv.KeyExtended, Text: "❤️", Mod: alt}, "\x1b❤️"},
		// What clients actually send for ESC followed at once by such a
		// character: ultraviolet's decoder makes it Alt and clears the text,
		// so nothing is left to type (an upstream limit, CLAUDE.md §1).
		{"alt without the text, as decoded", proto.Key{Code: uv.KeyExtended, Mod: alt}, ""},
		{"ctrl+heart types the heart", proto.Key{Code: uv.KeyExtended, Text: "❤️", Mod: ctrl}, "❤️"},
		{"several code points without text type nothing", proto.Key{Code: uv.KeyExtended}, ""},
		{"alt+shift+1 without shifted", proto.Key{Code: '1', Mod: alt | shift}, "\x1b1"},
	}
	kb := newKeyboard()
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := kb.typed(c.key); got != c.want {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

// With application cursor keys on (vim and nvim turn them on), plain arrows
// change form but modified ones don't, as in xterm. x/vt encodes the
// modified ones, so this pins that it keeps ignoring the mode for them.
func TestModifiedArrowsIgnoreCursorKeyMode(t *testing.T) {
	kb := newKeyboard()
	_, _ = kb.e.WriteString("\x1b[?1h")
	for _, c := range []struct {
		key  proto.Key
		want string
	}{
		{proto.Key{Code: vt.KeyLeft}, "\x1bOD"},
		{proto.Key{Code: vt.KeyLeft, Mod: uint16(uv.ModCtrl)}, "\x1b[1;5D"},
		{proto.Key{Code: vt.KeyUp, Mod: uint16(uv.ModShift)}, "\x1b[1;2A"},
	} {
		if got := kb.typed(c.key); got != c.want {
			t.Errorf("%v types %q, want %q", uv.Key{Code: c.key.Code, Mod: uv.KeyMod(c.key.Mod)}, got, c.want)
		}
	}
}

// Keys legacy terminals don't have type nothing, with or without modifiers.
// x/vt would type U+FFFD for them.
func TestKeysLegacyTerminalsLackTypeNothing(t *testing.T) {
	kb := newKeyboard()
	for _, code := range []rune{vt.KeyF13, vt.KeyF20, vt.KeyF63, vt.KeyMenu, vt.KeyPrintScreen, vt.KeyPause,
		vt.KeyKpBegin, vt.KeyCapsLock, vt.KeyLeftShift, vt.KeyMediaPlay} {
		for _, mod := range []uv.KeyMod{0, uv.ModCtrl, uv.ModAlt | uv.ModShift} {
			k := proto.Key{Code: code, Mod: uint16(mod)}
			if got := kb.typed(k); got != "" {
				t.Errorf("%v types %q, want nothing", uv.Key{Code: code, Mod: mod}, got)
			}
		}
	}
}

// Keys travel with ultraviolet's numeric codes (proto.Key), which it numbers
// with iota. These values are on the wire: if a library upgrade moves them,
// bump proto.Version. The first and last special keys pin everything between.
func TestKeyCodesArePinned(t *testing.T) {
	cases := []struct {
		name      string
		got, want int
	}{
		{"ModShift", int(uv.ModShift), 1},
		{"ModAlt", int(uv.ModAlt), 2},
		{"ModCtrl", int(uv.ModCtrl), 4},
		{"ModMeta", int(uv.ModMeta), 8},
		{"ModHyper", int(uv.ModHyper), 16},
		{"ModSuper", int(uv.ModSuper), 32},
		{"ModCapsLock", int(uv.ModCapsLock), 64},
		{"ModNumLock", int(uv.ModNumLock), 128},
		{"ModScrollLock", int(uv.ModScrollLock), 256},
		{"KeyEnter", int(uv.KeyEnter), '\r'},
		{"KeyTab", int(uv.KeyTab), '\t'},
		{"KeyBackspace", int(uv.KeyBackspace), 0x7f},
		{"KeyEscape", int(uv.KeyEscape), 0x1b},
		{"KeySpace", int(uv.KeySpace), ' '},
		{"KeyUp (first special key)", int(uv.KeyUp), 0x110001},
		{"KeyF1", int(uv.KeyF1), 0x11002c},
		{"KeyIsoLevel5Shift (last special key)", int(uv.KeyIsoLevel5Shift), 0x11008b},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %#x, want %#x", c.name, c.got, c.want)
		}
	}
}
