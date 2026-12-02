package client

import (
	"image/color"
	"strconv"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/R7rainz/gomux/internal/proto"
)

// drawScreen writes s into scr's cells. Run text comes from pane output, so
// control characters are removed: the user's terminal would act on them
// (CLAUDE.md §13). Characters are measured as the server's emulator measures
// them, by grapheme, so each lands in the column it has in the pane. Cells
// past a line's runs are left as they are: the caller clears them.
func drawScreen(scr uv.Screen, s proto.Screen) {
	var c uv.Cell // SetCell copies it, so one serves every cell
	for y, line := range s.Lines {
		x := 0
		for _, r := range line {
			c.Style = styleOf(r.Style)
			for text := Printable(r.Text); text != ""; text = text[len(c.Content):] {
				c.Content, c.Width = ansi.FirstGraphemeCluster(text, ansi.GraphemeWidth)
				if c.Content == "" {
					break
				}
				if c.Width > 0 {
					scr.SetCell(x, y, &c)
					x += c.Width
				}
			}
		}
	}
}

// placeCursor shows the cursor where the pane has it, in its shape, or hides
// it. Only what changed is written to the terminal; styled reports whether
// that included the cursor's style.
func placeCursor(scr *uv.TerminalScreen, s proto.Screen) (styled bool) {
	c := s.Cursor
	if c.Hidden || s.Cols < 1 || s.Rows < 1 {
		if scr.CursorVisible() {
			scr.HideCursor()
		}
		return false
	}
	scr.SetCursorPosition(min(max(c.X, 0), s.Cols-1), min(max(c.Y, 0), s.Rows-1))
	if shape, blink := scr.CursorStyle(); shape != cursorShapes[c.Shape] || blink != c.Blink {
		scr.SetCursorStyle(cursorShapes[c.Shape], c.Blink) // unknown: a block
		styled = true
	}
	if !scr.CursorVisible() {
		scr.ShowCursor()
	}
	return styled
}

// styleOf is st as ultraviolet draws it. Values it doesn't know (from a newer
// server) are left out.
func styleOf(st proto.Style) uv.Style {
	s := uv.Style{
		Fg:             colorOf(st.Fg),
		Bg:             colorOf(st.Bg),
		UnderlineColor: colorOf(st.UnderlineColor),
		Underline:      underlines[st.Underline],
	}
	for _, a := range attrs {
		if st.Attrs&a.from != 0 {
			s.Attrs |= a.to
		}
	}
	return s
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

// The mappings from the protocol's values to ultraviolet's.
var (
	attrs = []struct {
		from proto.Attr
		to   uint8
	}{
		{proto.AttrBold, uv.AttrBold},
		{proto.AttrFaint, uv.AttrFaint},
		{proto.AttrItalic, uv.AttrItalic},
		{proto.AttrBlink, uv.AttrBlink},
		{proto.AttrReverse, uv.AttrReverse},
		{proto.AttrConceal, uv.AttrConceal},
		{proto.AttrStrikethrough, uv.AttrStrikethrough},
	}
	underlines = map[proto.Underline]uv.Underline{
		proto.UnderlineSingle: uv.UnderlineSingle,
		proto.UnderlineDouble: uv.UnderlineDouble,
		proto.UnderlineCurly:  uv.UnderlineCurly,
		proto.UnderlineDotted: uv.UnderlineDotted,
		proto.UnderlineDashed: uv.UnderlineDashed,
	}
	cursorShapes = map[proto.CursorShape]uv.CursorShape{
		proto.CursorBlock:     uv.CursorBlock,
		proto.CursorUnderline: uv.CursorUnderline,
		proto.CursorBar:       uv.CursorBar,
	}
)
