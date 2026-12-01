package term

import (
	"errors"
	"image/color"
	"os"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"

	"github.com/R7rainz/gomux/internal/proto"
)

// Pane is a program on a PTY plus the terminal emulator that keeps its screen
// (CLAUDE.md §6.3, §6.7). Its methods are safe for concurrent use.
type Pane struct {
	t   *Term
	mu  sync.Mutex // guards every emulator call except reads of its reply pipe, and the mode fields below
	emu *vt.Emulator

	bracketedPaste bool          // the program turned on bracketed paste (mode 2004)
	changed        chan struct{} // see Changed

	// A synchronized frame (mode 2026) is being drawn: output doesn't signal
	// Changed until it ends, or until syncEnd fires after syncCap.
	syncing bool
	syncGen int // tells a late syncEnd for an earlier frame from the current one
	syncEnd *time.Timer
	held    proto.Screen // the last complete screen, which Snapshot returns meanwhile
}

// StartPane runs the program described by s with a new emulator of the same
// size as its output. s.Output must be nil: the emulator receives the output.
func StartPane(s Spec) (*Pane, error) {
	if s.Output != nil {
		return nil, errors.New("term: StartPane sets Spec.Output itself")
	}
	if err := checkSize(s.Cols, s.Rows); err != nil {
		return nil, err
	}
	p := newPane(s.Cols, s.Rows)
	s.Output = screenWriter{p}
	t, err := Start(s)
	if err != nil {
		return nil, err
	}
	p.t = t
	go p.drainReplies()
	go func() { <-t.Done(); _ = p.emu.Close() }() // ends drainReplies
	return p, nil
}

// newPane is a pane's emulator side, ready for output, without a program.
func newPane(cols, rows int) *Pane {
	p := &Pane{emu: vt.NewEmulator(cols, rows), changed: make(chan struct{}, 1)}
	// shortcut: no scrollback, since nothing can show it; Phase 5 sets the
	// configured size (general.scrollback). x/vt's SetScrollbackSize can't
	// do this: it ignores 0, and misses the alternate screen, which would keep
	// 10,000 lines of what vim and less scroll and clear.
	p.emu.SetScrollbackSize(1) // in case screens can't reach them
	for _, scr := range screens(p.emu) {
		scr.SetScrollback(nil)
	}
	// Mode changes, including the ones a full reset (ESC c) makes, all go
	// through these callbacks, which run inside emulator calls, under p.mu.
	p.emu.SetCallbacks(vt.Callbacks{
		EnableMode:  func(m ansi.Mode) { p.modeChanged(m, true) },
		DisableMode: func(m ansi.Mode) { p.modeChanged(m, false) },
	})
	// x/vt answers a query for synchronized output with "not recognized" until
	// the mode has been set once, and programs that ask first (nvim) would
	// then never use it. Setting it off makes the answer "reset": supported.
	_, _ = p.emu.WriteString(ansi.ResetModeSynchronizedOutput)
	return p
}

// modeChanged follows the modes the pane acts on. It runs inside emulator
// calls, under p.mu.
func (p *Pane) modeChanged(m ansi.Mode, on bool) {
	switch m {
	case ansi.ModeBracketedPaste:
		p.bracketedPaste = on
	case ansi.ModeSynchronizedOutput:
		switch {
		case on && !p.syncing:
			p.syncing = true
			p.held = snapshot(p.emu)
			p.syncGen++
			gen := p.syncGen
			p.syncEnd = time.AfterFunc(syncCap, func() {
				p.mu.Lock()
				defer p.mu.Unlock()
				if p.syncing && p.syncGen == gen {
					p.syncing = false
					p.markChanged()
				}
			})
		case !on && p.syncing:
			p.syncing = false
			p.syncEnd.Stop()
			p.markChanged() // here, not after the write: the next frame may start in the same one
		}
	}
}

// syncCap is how long a synchronized frame may stay open before its output
// signals anyway, as in tmux: a program that dies mid-frame can't freeze its
// pane.
var syncCap = time.Second

// screenWriter feeds the program's output to the pane's emulator.
type screenWriter struct{ p *Pane }

func (w screenWriter) Write(b []byte) (int, error) {
	w.p.mu.Lock()
	defer w.p.mu.Unlock()
	n, err := w.p.emu.Write(b)
	if !w.p.syncing { // a frame still being drawn signals when it ends
		w.p.markChanged()
	}
	return n, err
}

// drainReplies hands the emulator's query replies and encoded input to the
// program. The emulator writes them into a synchronous pipe while p.mu is
// held, so this loop must never block: Term.Write queues without blocking,
// and once the queue is full (the program isn't reading its input) the bytes
// are dropped, so a stuck program stalls only its own input (CLAUDE.md §6.3).
func (p *Pane) drainReplies() {
	buf := make([]byte, 4096)
	for {
		n, err := p.emu.Read(buf)
		if n > 0 {
			_, _ = p.t.Write(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// SendKey types a key, encoded for the modes the program has turned on
// (application cursor keys, for example) as a legacy terminal would send it
// (see legacyKey). After Done it does nothing.
func (p *Pane) SendKey(k proto.Key) {
	p.mu.Lock()
	defer p.mu.Unlock()
	sendKey(p.emu, k)
}

// Paste sends text as one paste, bracketed if the program turned that on.
// ESC and C1 controls are removed from text, so it can't end the bracket
// early and have the rest run as typed input (CLAUDE.md §13). Line breaks
// are sent as CR, which is what Enter sends, as real terminals and tmux do.
//
// A paste is all or nothing: it goes to the Term in a single Write, which
// takes it whole into an idle input queue, or refuses it whole with an error
// while the program isn't reading. (x/vt's own Paste goes through the reply
// pipe, which the drain hands on in pieces, so a full queue could cut a paste
// or drop its closing bracket.) After Done it returns ErrExited.
func (p *Pane) Paste(text string) error {
	text = strings.Map(func(r rune) rune {
		if r == ansi.ESC || (r >= 0x80 && r <= 0x9f) {
			return -1
		}
		return r
	}, strings.NewReplacer("\r\n", "\r", "\n", "\r").Replace(text))
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.bracketedPaste {
		text = ansi.BracketedPasteStart + text + ansi.BracketedPasteEnd
	}
	// A barrier: the reply drain takes this empty pipe write only after it has
	// handed everything written before it to the Term, so the paste can't
	// overtake keys still on their way. Written to the pipe itself, since
	// x/vt v0.1.1's SendText skips empty writes.
	_, _ = p.emu.InputPipe().Write(nil)
	_, err := p.t.Write([]byte(text))
	return err
}

// Resize sets the new size on the PTY, then on the emulator. Both happen
// under p.mu, which the program's output also needs, so its redraw after
// SIGWINCH reaches an emulator that already has the new size. If the PTY
// refuses (the program has exited), nothing changes.
func (p *Pane) Resize(cols, rows int) error {
	if err := checkSize(cols, rows); err != nil {
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.t.Resize(cols, rows); err != nil {
		return err
	}
	p.emu.Resize(cols, rows)
	p.markChanged()
	return nil
}

// Snapshot returns the visible screen, all from one moment. After Done it
// returns the last screen.
func (p *Pane) Snapshot() proto.Screen {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.syncing {
		return p.held // never half a frame, whoever asks (a resize, a client attaching)
	}
	return snapshot(p.emu)
}

// Changed receives a value after the screen may have changed: after output
// reached the emulator, and after a resize. Values don't queue up: one stands
// for any number of changes, so take a fresh Snapshot after receiving it. It
// is never closed; Done reports the end.
func (p *Pane) Changed() <-chan struct{} { return p.changed }

func (p *Pane) markChanged() {
	select {
	case p.changed <- struct{}{}:
	default: // one is already waiting
	}
}

// Kill stops the program; see Term.Kill.
func (p *Pane) Kill() { p.t.Kill() }

// Done is closed once the program has ended; see Term.Done.
func (p *Pane) Done() <-chan struct{} { return p.t.Done() }

// ExitState reports how the program ended. Valid after Done is closed.
func (p *Pane) ExitState() *os.ProcessState { return p.t.ExitState() }

// Pid is the program's process ID and process-group ID.
func (p *Pane) Pid() int { return p.t.Pid() }

// screens returns the emulator's main and alternate screens, which x/vt keeps
// private, or nil if its layout has changed (TestPaneKeepsNoScrollback fails
// then).
func screens(e *vt.Emulator) []*vt.Screen {
	scrs := reflect.ValueOf(e).Elem().FieldByName("scrs")
	if scrs.Kind() != reflect.Array || scrs.Type().Elem() != reflect.TypeFor[vt.Screen]() {
		return nil
	}
	out := make([]*vt.Screen, scrs.Len())
	for i := range out {
		out[i] = (*vt.Screen)(unsafe.Pointer(scrs.Index(i).UnsafeAddr())) // exact: the type is checked above
	}
	return out
}

func snapshot(e *vt.Emulator) proto.Screen {
	cols, rows := e.Width(), e.Height()
	s := proto.Screen{Cols: cols, Rows: rows, Lines: make([]proto.Line, rows)}
	for y := range rows {
		s.Lines[y] = lineAt(e, y, cols)
	}
	pos := e.CursorPosition()
	shape, blink := e.CursorStyle()
	s.Cursor = proto.Cursor{X: pos.X, Y: pos.Y, Hidden: e.CursorHidden(), Shape: cursorShapes[shape], Blink: blink}
	return s
}

// lineAt converts row y into runs of equally styled text, without the
// default-styled blanks at its end.
func lineAt(e *vt.Emulator, y, cols int) proto.Line {
	l := proto.Line{}
	var text strings.Builder
	var st proto.Style
	var last uv.Style // the emulator's style that st was converted from
	flush := func() {
		if text.Len() > 0 {
			l = append(l, proto.Run{Text: text.String(), Style: st})
			text.Reset()
		}
	}
	for x := range cols {
		c := e.CellAt(x, y)
		if c == nil {
			c = &uv.EmptyCell
		}
		if c.Width == 0 {
			continue // the second column of a wide character
		}
		// Converting is the costly part of a snapshot, and most cells repeat
		// their neighbor's style.
		if !sameStyle(&c.Style, &last) {
			last = c.Style
			if s := styleOf(&c.Style); s != st {
				flush()
				st = s
			}
		}
		if c.Content == "" {
			text.WriteByte(' ')
		} else {
			text.WriteString(c.Content)
		}
	}
	flush()
	if n := len(l); n > 0 && l[n-1].Style == (proto.Style{}) {
		if t := strings.TrimRight(l[n-1].Text, " "); t == "" {
			l = l[:n-1]
		} else {
			l[n-1].Text = t
		}
	}
	return l
}

// sameStyle reports whether a and b are certainly the same style. Not x/vt's
// Style.Equal: it matches colors by RGB, so palette 9, palette 196 and
// #ff0000 would merge into one run.
func sameStyle(a, b *uv.Style) bool {
	return a.Attrs == b.Attrs && a.Underline == b.Underline &&
		sameColor(a.Fg, b.Fg) && sameColor(a.Bg, b.Bg) && sameColor(a.UnderlineColor, b.UnderlineColor)
}

// sameColor compares the color types x/vt stores. == panics on a type that
// can't be compared, and a panic here would stop the server, so any other
// type counts as different, which only costs a conversion.
func sameColor(a, b color.Color) bool {
	switch a.(type) {
	case nil, ansi.BasicColor, ansi.IndexedColor, color.RGBA, color.CMYK, color.Alpha16:
		return a == b
	}
	return false
}

func styleOf(s *uv.Style) proto.Style {
	var attrs proto.Attr
	for _, m := range attrMap {
		if s.Attrs&m.from != 0 {
			attrs |= m.to
		}
	}
	return proto.Style{
		Fg:             colorOf(s.Fg),
		Bg:             colorOf(s.Bg),
		UnderlineColor: colorOf(s.UnderlineColor),
		Attrs:          attrs,
		Underline:      underlines[s.Underline],
	}
}

// colorOf keeps palette colors as palette indexes, so the user's terminal
// theme applies to them, and sends only true colors as RGB.
func colorOf(c color.Color) proto.Color {
	switch c := c.(type) {
	case nil:
		return ""
	case ansi.BasicColor:
		return proto.Color(strconv.Itoa(int(c)))
	case ansi.IndexedColor:
		return proto.Color(strconv.Itoa(int(c)))
	default:
		r, g, b, _ := c.RGBA()
		r, g, b = r>>8&0xff, g>>8&0xff, b>>8&0xff // masked: an index past hex would panic
		const hex = "0123456789abcdef"
		return proto.Color([]byte{'#', hex[r>>4], hex[r&15], hex[g>>4], hex[g&15], hex[b>>4], hex[b&15]})
	}
}

// The mappings from x/vt's values to the protocol's, which must not move
// when the library changes.
var (
	attrMap = []struct {
		from uint8
		to   proto.Attr
	}{
		{uv.AttrBold, proto.AttrBold},
		{uv.AttrFaint, proto.AttrFaint},
		{uv.AttrItalic, proto.AttrItalic},
		{uv.AttrBlink | uv.AttrRapidBlink, proto.AttrBlink},
		{uv.AttrReverse, proto.AttrReverse},
		{uv.AttrConceal, proto.AttrConceal},
		{uv.AttrStrikethrough, proto.AttrStrikethrough},
	}
	underlines = map[uv.Underline]proto.Underline{
		uv.UnderlineSingle: proto.UnderlineSingle,
		uv.UnderlineDouble: proto.UnderlineDouble,
		uv.UnderlineCurly:  proto.UnderlineCurly,
		uv.UnderlineDotted: proto.UnderlineDotted,
		uv.UnderlineDashed: proto.UnderlineDashed,
	}
	cursorShapes = map[vt.CursorStyle]proto.CursorShape{
		vt.CursorBlock:     proto.CursorBlock,
		vt.CursorUnderline: proto.CursorUnderline,
		vt.CursorBar:       proto.CursorBar,
	}
)
