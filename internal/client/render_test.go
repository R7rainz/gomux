package client

import (
	"fmt"
	"testing"

	"github.com/R7rainz/gomux/internal/proto"
)

func TestRenderStylesEachRun(t *testing.T) {
	cases := []struct {
		name string
		line proto.Line
		want string
	}{
		{"plain text", proto.Line{{Text: "hi there"}}, "hi there"},
		{"bold and italic", proto.Line{{Text: "b", Style: proto.Style{Attrs: proto.AttrBold | proto.AttrItalic}}}, "\x1b[1;3mb\x1b[m"},
		{"every attribute", proto.Line{{Text: "x", Style: proto.Style{Attrs: 127}}}, "\x1b[1;2;3;5;7;8;9mx\x1b[m"},
		{"basic, bright and indexed colors", proto.Line{
			{Text: "a", Style: proto.Style{Fg: "1"}},
			{Text: "b", Style: proto.Style{Fg: "9", Bg: "4"}},
			{Text: "c", Style: proto.Style{Fg: "200"}},
		}, "\x1b[31ma\x1b[m\x1b[91;44mb\x1b[m\x1b[38;5;200mc\x1b[m"},
		{"truecolor", proto.Line{{Text: "t", Style: proto.Style{Fg: "#ff6400", Bg: "#000000"}}}, "\x1b[38;2;255;100;0;48;2;0;0;0mt\x1b[m"},
		{"curly underline with a color", proto.Line{{Text: "u", Style: proto.Style{Underline: proto.UnderlineCurly, UnderlineColor: "9"}}}, "\x1b[4:3;58;5;9mu\x1b[m"},
		{"each underline style", proto.Line{
			{Text: "1", Style: proto.Style{Underline: proto.UnderlineSingle}},
			{Text: "2", Style: proto.Style{Underline: proto.UnderlineDouble}},
			{Text: "4", Style: proto.Style{Underline: proto.UnderlineDotted}},
			{Text: "5", Style: proto.Style{Underline: proto.UnderlineDashed}},
		}, "\x1b[4m1\x1b[m\x1b[4:2m2\x1b[m\x1b[4:4m4\x1b[m\x1b[4:5m5\x1b[m"},
		{"unknown colors and underlines are dropped", proto.Line{{Text: "?", Style: proto.Style{Fg: "#zz0000", Bg: "999", Underline: 42}}}, "\x1b[m?\x1b[m"},
		{"wide characters as they are", proto.Line{{Text: "日本👍🏽"}}, "日本👍🏽"},
		// Pane output must not reach the user's terminal as control sequences
		// (CLAUDE.md §13): C0 (ESC, BEL), DEL and C1 (CSI, OSC) are removed.
		{"control characters removed", proto.Line{{Text: "a\x1b]52;c;ZXZpbA==\x07b\x7f\u009b6n\u009dc"}}, "a]52;c;ZXZpbA==b6nc"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := render(proto.Screen{Cols: 20, Rows: 1, Lines: []proto.Line{c.line}}); got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}

func TestRenderJoinsLines(t *testing.T) {
	s := proto.Screen{Cols: 5, Rows: 3, Lines: []proto.Line{{{Text: "one"}}, {}, {{Text: "three"}}}}
	if got, want := render(s), "one\n\nthree"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := render(proto.Screen{}); got != "" {
		t.Fatalf("no screen yet: got %q, want nothing", got)
	}
}

// busyScreen is 200x50 with a truecolor change every 4 cells, as in the
// server's BenchmarkSnapshot.
func busyScreen() proto.Screen {
	s := proto.Screen{Cols: 200, Rows: 50, Lines: make([]proto.Line, 50)}
	for y := range 50 {
		for x := range 50 {
			s.Lines[y] = append(s.Lines[y], proto.Run{Text: "abcd", Style: proto.Style{
				Fg: proto.Color(fmt.Sprintf("#%02x%02x00", x*5, y*5)),
				Bg: proto.Color(fmt.Sprintf("#00%02x%02x", x*5, y*5)),
			}})
		}
	}
	return s
}

func BenchmarkRender(b *testing.B) {
	s := busyScreen()
	b.ReportAllocs()
	for b.Loop() {
		render(s)
	}
}
