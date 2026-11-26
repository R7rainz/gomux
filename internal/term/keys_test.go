package term

import (
	"testing"
	"unicode"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/vt"

	"github.com/R7rainz/gomux/internal/proto"
)

// keyboard types keys into an emulator with no program behind it and returns
// the bytes each one produces.
type keyboard struct{ e *vt.Emulator }

func newKeyboard() keyboard { return keyboard{vt.NewEmulator(80, 24)} }

func (kb keyboard) typed(k proto.Key) string {
	done := make(chan struct{})
	go func() { sendKey(kb.e, k); close(done) }()
	// sendKey makes exactly one pipe write, even an empty one.
	buf := make([]byte, 64)
	n, _ := kb.e.Read(buf)
	<-done
	return string(buf[:n])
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

// x/vt sends nothing for combinations it has no case for, such as shift+enter
// or ctrl+left (see legacyKey). Every common key must type something with
// every combination of shift, ctrl and alt.
func TestEveryKeyCombinationTypesSomething(t *testing.T) {
	var codes []rune
	for _, r := range "abcdefghijklmnopqrstuvwxyz0123456789`-=[]\\;',./ " {
		codes = append(codes, r)
	}
	codes = append(codes, vt.KeyEnter, vt.KeyTab, vt.KeyBackspace, vt.KeyEscape,
		vt.KeyUp, vt.KeyDown, vt.KeyLeft, vt.KeyRight,
		vt.KeyHome, vt.KeyEnd, vt.KeyPgUp, vt.KeyPgDown, vt.KeyInsert, vt.KeyDelete)
	for f := vt.KeyF1; f <= vt.KeyF12; f++ {
		codes = append(codes, f)
	}
	kb := newKeyboard()
	for _, code := range codes {
		for mod := range uv.KeyMod(8) { // every combination of shift(1), alt(2) and ctrl(4)
			k := clientKey(code, mod)
			if got := kb.typed(k); got == "" {
				t.Errorf("%v types nothing", uv.Key{Code: k.Code, Text: k.Text, Mod: mod})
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
