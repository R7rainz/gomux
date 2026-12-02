package client

import (
	"bytes"
	"fmt"
	"image/color"
	"io"
	"reflect"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/R7rainz/gomux/internal/proto"
)

// drawn draws s on a buffer of its size.
func drawn(s proto.Screen) uv.ScreenBuffer {
	b := uv.NewScreenBuffer(s.Cols, s.Rows)
	drawScreen(b, s)
	return b
}

func TestDrawStylesEachCell(t *testing.T) {
	cases := []struct {
		name  string
		style proto.Style
		want  uv.Style
	}{
		{"plain text", proto.Style{}, uv.Style{}},
		{"bold and italic", proto.Style{Attrs: proto.AttrBold | proto.AttrItalic}, uv.Style{Attrs: uv.AttrBold | uv.AttrItalic}},
		{"every attribute", proto.Style{Attrs: 127}, uv.Style{Attrs: uv.AttrBold | uv.AttrFaint | uv.AttrItalic | uv.AttrBlink | uv.AttrReverse | uv.AttrConceal | uv.AttrStrikethrough}},
		{"a basic color", proto.Style{Fg: "1"}, uv.Style{Fg: ansi.BasicColor(1)}},
		{"bright and indexed colors", proto.Style{Fg: "9", Bg: "200"}, uv.Style{Fg: ansi.BasicColor(9), Bg: ansi.IndexedColor(200)}},
		{"truecolor", proto.Style{Fg: "#ff6400", Bg: "#000000"}, uv.Style{Fg: color.RGBA{255, 100, 0, 255}, Bg: color.RGBA{0, 0, 0, 255}}},
		{"curly underline with a color", proto.Style{Underline: proto.UnderlineCurly, UnderlineColor: "9"}, uv.Style{Underline: uv.UnderlineCurly, UnderlineColor: ansi.BasicColor(9)}},
		{"single underline", proto.Style{Underline: proto.UnderlineSingle}, uv.Style{Underline: uv.UnderlineSingle}},
		{"double underline", proto.Style{Underline: proto.UnderlineDouble}, uv.Style{Underline: uv.UnderlineDouble}},
		{"dotted underline", proto.Style{Underline: proto.UnderlineDotted}, uv.Style{Underline: uv.UnderlineDotted}},
		{"dashed underline", proto.Style{Underline: proto.UnderlineDashed}, uv.Style{Underline: uv.UnderlineDashed}},
		{"unknown values are dropped", proto.Style{Fg: "#zz0000", Bg: "999", Underline: 42, Attrs: 128}, uv.Style{}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := drawn(proto.Screen{Cols: 4, Rows: 1, Lines: []proto.Line{{{Text: "x", Style: c.style}}}})
			cell := b.CellAt(0, 0)
			if cell.Content != "x" || cell.Width != 1 || !reflect.DeepEqual(cell.Style, c.want) {
				t.Errorf("got %q (width %d) styled %+v, want \"x\" styled %+v", cell.Content, cell.Width, cell.Style, c.want)
			}
		})
	}
}

// Each character lands in the column it has in the pane: wide ones take two,
// measured by grapheme as the server's emulator measures them.
func TestDrawPutsCharactersInTheirColumns(t *testing.T) {
	b := drawn(proto.Screen{Cols: 12, Rows: 2, Lines: []proto.Line{
		{{Text: "日本"}, {Text: "👍🏽❤️", Style: proto.Style{Fg: "1"}}, {Text: "ab"}},
		{{Text: "one"}, {Text: " two"}},
	}})
	want := []struct {
		x, y    int
		content string
		width   int
	}{
		{0, 0, "日", 2}, {2, 0, "本", 2}, {4, 0, "👍🏽", 2}, {6, 0, "❤️", 2}, {8, 0, "a", 1}, {9, 0, "b", 1},
		{0, 1, "o", 1}, {2, 1, "e", 1}, {3, 1, " ", 1}, {6, 1, "o", 1},
	}
	for _, w := range want {
		if c := b.CellAt(w.x, w.y); c.Content != w.content || c.Width != w.width {
			t.Errorf("(%d, %d) is %q width %d, want %q width %d", w.x, w.y, c.Content, c.Width, w.content, w.width)
		}
	}
	if c := b.CellAt(10, 0); c.Content != " " {
		t.Errorf("after the last run: %q, want a blank", c.Content)
	}
}

// Pane output must not reach the user's terminal as control sequences
// (CLAUDE.md §13): C0 (ESC, BEL), DEL and C1 (CSI, OSC) never get into a cell.
func TestDrawRemovesControlCharacters(t *testing.T) {
	b := drawn(proto.Screen{Cols: 30, Rows: 1, Lines: []proto.Line{{{Text: "a\x1b]52;c;ZXZpbA==\x07b\x7f\u009b6n\u009dc"}}}})
	var got strings.Builder
	for x := range 30 {
		c := b.CellAt(x, 0).Content
		for _, r := range c {
			if r < 0x20 || r >= 0x7f && r < 0xa0 {
				t.Errorf("cell %d holds control character %U", x, r)
			}
		}
		got.WriteString(c)
	}
	if g, want := strings.TrimRight(got.String(), " "), "a]52;c;ZXZpbA==b6nc"; g != want {
		t.Errorf("got %q, want %q", g, want)
	}
}

func TestPlaceCursorShowsMovesAndHidesIt(t *testing.T) {
	var out bytes.Buffer
	scr := uv.NewTerminalScreen(&out, nil)
	scr.Resize(10, 2)
	s := proto.Screen{Cols: 10, Rows: 2, Cursor: proto.Cursor{X: 4, Y: 1, Shape: proto.CursorBar, Blink: true}}
	if !placeCursor(scr, s) {
		t.Error("a bar cursor isn't reported as styled")
	}
	x, y := scr.CursorPosition()
	if shape, blink := scr.CursorStyle(); !scr.CursorVisible() || x != 4 || y != 1 || shape != uv.CursorBar || !blink {
		t.Errorf("cursor visible %v at (%d, %d), %v blinking %v", scr.CursorVisible(), x, y, shape, blink)
	}

	if err := scr.Flush(); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if placeCursor(scr, s) {
		t.Error("an unchanged cursor is reported as styled")
	}
	if err := scr.Flush(); err != nil {
		t.Fatal(err)
	}
	if out.Len() > 0 {
		t.Errorf("an unchanged cursor wrote %q", out.String())
	}

	s.Cursor = proto.Cursor{X: 99, Y: -3}
	placeCursor(scr, s)
	if x, y := scr.CursorPosition(); x != 9 || y != 0 {
		t.Errorf("a cursor off the screen is at (%d, %d), want clamped to (9, 0)", x, y)
	}
	s.Cursor.Hidden = true
	placeCursor(scr, s)
	if scr.CursorVisible() {
		t.Error("a hidden cursor is visible")
	}
}

// busyScreen is 200x50 with a truecolor change every 4 cells, as in the
// server's BenchmarkSnapshot; frame shifts the colors, so every cell changes.
func busyScreen(frame int) proto.Screen {
	s := proto.Screen{Cols: 200, Rows: 50, Lines: make([]proto.Line, 50)}
	for y := range 50 {
		for x := range 50 {
			s.Lines[y] = append(s.Lines[y], proto.Run{Text: "abcd", Style: proto.Style{
				Fg: proto.Color(fmt.Sprintf("#%02x%02x00", x*5, y*5+frame)),
				Bg: proto.Color(fmt.Sprintf("#00%02x%02x", x*5+frame, y*5)),
			}})
		}
	}
	return s
}

// BenchmarkDraw draws a frame in which every cell changed and writes it out,
// as Attach does.
func BenchmarkDraw(b *testing.B) {
	frames := []proto.Screen{busyScreen(0), busyScreen(1)}
	v := &view{scr: uv.NewTerminalScreen(io.Discard, []string{"TERM=xterm-256color", "COLORTERM=truecolor"}), ready: true}
	v.scr.EnterAltScreen()
	v.scr.Resize(200, 50)
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		if err := v.show(frames[i%2]); err != nil {
			b.Fatal(err)
		}
		i++
	}
}
