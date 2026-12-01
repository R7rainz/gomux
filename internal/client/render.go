package client

import (
	"image/color"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/R7rainz/gomux/internal/proto"
)

// render draws s as text for Bubble Tea's renderer: one line per row, each
// run with its own SGR style. The text comes from pane output, so control
// characters are removed: the user's terminal would act on them
// (CLAUDE.md §13).
func render(s proto.Screen) string {
	var b strings.Builder
	for y, line := range s.Lines {
		if y > 0 {
			b.WriteByte('\n')
		}
		for _, r := range line {
			text := Printable(r.Text)
			if r.Style == (proto.Style{}) {
				b.WriteString(text)
				continue
			}
			b.WriteString(sgr(r.Style))
			b.WriteString(text)
			b.WriteString(ansi.ResetStyle)
		}
	}
	return b.String()
}

// sgr is the escape sequence that sets st. Values it doesn't know (from a
// newer server) are left out.
func sgr(st proto.Style) string {
	var s ansi.Style
	for _, a := range attrs {
		if st.Attrs&a.attr != 0 {
			s = a.set(s)
		}
	}
	if u, ok := underlines[st.Underline]; ok {
		s = s.UnderlineStyle(u)
	}
	if c := colorOf(st.Fg); c != nil {
		s = s.ForegroundColor(c)
	}
	if c := colorOf(st.Bg); c != nil {
		s = s.BackgroundColor(c)
	}
	if c := colorOf(st.UnderlineColor); c != nil {
		s = s.UnderlineColor(c)
	}
	return s.String()
}

// colorOf turns a protocol color into what x/ansi writes: palette entries as
// palette indexes, so the user's theme applies, and "#rrggbb" as true color.
func colorOf(c proto.Color) color.Color {
	if len(c) == 7 && c[0] == '#' {
		if v, err := strconv.ParseUint(string(c[1:]), 16, 32); err == nil {
			return color.RGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
		}
		return nil
	}
	n, err := strconv.ParseUint(string(c), 10, 8)
	switch {
	case err != nil:
		return nil // "" (the default color) or unknown
	case n < 16:
		return ansi.BasicColor(n)
	default:
		return ansi.IndexedColor(n)
	}
}

var (
	attrs = []struct {
		attr proto.Attr
		set  func(ansi.Style) ansi.Style
	}{
		{proto.AttrBold, ansi.Style.Bold},
		{proto.AttrFaint, ansi.Style.Faint},
		{proto.AttrItalic, func(s ansi.Style) ansi.Style { return s.Italic(true) }},
		{proto.AttrBlink, func(s ansi.Style) ansi.Style { return s.Blink(true) }},
		{proto.AttrReverse, func(s ansi.Style) ansi.Style { return s.Reverse(true) }},
		{proto.AttrConceal, func(s ansi.Style) ansi.Style { return s.Conceal(true) }},
		{proto.AttrStrikethrough, func(s ansi.Style) ansi.Style { return s.Strikethrough(true) }},
	}
	underlines = map[proto.Underline]ansi.Underline{
		proto.UnderlineSingle: ansi.UnderlineSingle,
		proto.UnderlineDouble: ansi.UnderlineDouble,
		proto.UnderlineCurly:  ansi.UnderlineCurly,
		proto.UnderlineDotted: ansi.UnderlineDotted,
		proto.UnderlineDashed: ansi.UnderlineDashed,
	}
)
