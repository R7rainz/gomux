package client

import (
	"encoding/json"
	"fmt"
	"io"

	tea "charm.land/bubbletea/v2"

	"github.com/R7rainz/gomux/internal/proto"
)

// How an attached session ended. The caller prints it as "[exited]", like
// tmux, once the terminal is restored.
const (
	Exited       = "exited"        // the session's program exited
	ServerExited = "server exited" // the connection to the server dropped
)

type (
	screenMsg proto.Screen
	closedMsg struct{}
	goneMsg   struct{ err error }
)

// Attach shows the session this connection is attached to (after
// session.new) on the terminal in and out, and sends it the user's keys,
// pastes and size, until the session ends or the connection drops. Bubble
// Tea restores the terminal before Attach returns how it ended: Exited or
// ServerExited.
func (c *Conn) Attach(in io.Reader, out io.Writer) (string, error) {
	m := &model{conn: c}
	p := tea.NewProgram(m, tea.WithInput(in), tea.WithOutput(out))
	go c.readEvents(p)
	if _, err := p.Run(); err != nil {
		return "", err
	}
	return m.ended, nil
}

// readEvents passes the server's events to p until the session ends or the
// connection drops. It runs outside Bubble Tea's own panic recovery, so it
// recovers itself: the program must still quit and restore the terminal.
func (c *Conn) readEvents(p *tea.Program) {
	defer func() {
		if r := recover(); r != nil {
			p.Send(goneMsg{fmt.Errorf("reading events: %v", r)})
		}
	}()
	for {
		m, err := proto.Read(c.c)
		if err != nil {
			p.Send(goneMsg{err})
			return
		}
		switch m.Type {
		case proto.TypePaneScreen:
			var s proto.Screen
			if json.Unmarshal(m.Payload, &s) == nil {
				p.Send(screenMsg(s))
			}
		case proto.TypeSessionClosed:
			p.Send(closedMsg{})
			return
		}
	}
}

// send writes an event (a message without a request ID). A failed write is
// left to readEvents, which sees the connection drop.
func (c *Conn) send(typ string, payload any) {
	b, err := json.Marshal(payload)
	if err != nil {
		return
	}
	_ = proto.Write(c.c, proto.Message{Version: proto.Version, Type: typ, Payload: b})
}

// model is the attached session as Bubble Tea sees it: the pane's latest
// screen, drawn full-window.
type model struct {
	conn   *Conn
	screen proto.Screen
	ended  string
}

func (m *model) Init() tea.Cmd { return nil }

// Update sends input to the server as it arrives. Writing here, on Bubble
// Tea's one update goroutine, keeps keys, pastes and sizes in order; a
// command per event would run concurrently and could reorder them.
func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case screenMsg:
		m.screen = proto.Screen(msg)
	case closedMsg:
		m.ended = Exited
		return m, tea.Quit
	case goneMsg:
		m.ended = ServerExited
		return m, tea.Quit
	case tea.KeyPressMsg:
		m.conn.send(proto.TypeInputKey, keyOf(msg))
	case tea.PasteMsg:
		m.conn.send(proto.TypeInputPaste, proto.Paste{Text: msg.Content})
	case tea.WindowSizeMsg:
		m.conn.send(proto.TypeClientResize, proto.Size{Cols: msg.Width, Rows: msg.Height})
	}
	return m, nil
}

// View draws the screen on the alternate screen. The mouse stays the
// terminal's, so its own text selection keeps working (CLAUDE.md §6.7).
func (m *model) View() tea.View {
	v := tea.NewView(render(m.screen))
	v.AltScreen = true
	v.KeyboardEnhancements.ReportAlternateKeys = true // base and shifted codes for keyOf
	v.Cursor = cursorOf(m.screen)
	return v
}

// cursorOf places the cursor where the pane has it, or hides it.
func cursorOf(s proto.Screen) *tea.Cursor {
	c := s.Cursor
	if c.Hidden || s.Cols < 1 || s.Rows < 1 {
		return nil
	}
	cur := tea.NewCursor(min(max(c.X, 0), s.Cols-1), min(max(c.Y, 0), s.Rows-1))
	cur.Shape = cursorShapes[c.Shape] // unknown: a block
	cur.Blink = c.Blink
	return cur
}

var cursorShapes = map[proto.CursorShape]tea.CursorShape{
	proto.CursorBlock:     tea.CursorBlock,
	proto.CursorUnderline: tea.CursorUnderline,
	proto.CursorBar:       tea.CursorBar,
}

// keyOf is a key press as the server takes it: ultraviolet's key codes and
// modifier bits, which Bubble Tea and the server's emulator share (pinned by
// TestKeyCodesArePinned), with the shifted and base codes that terminals
// with the kitty keyboard protocol report.
func keyOf(k tea.KeyPressMsg) proto.Key {
	return proto.Key{Code: k.Code, Text: k.Text, Mod: uint16(k.Mod), Shifted: k.ShiftedCode, Base: k.BaseCode}
}
