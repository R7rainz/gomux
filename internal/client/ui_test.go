package client

import (
	"encoding/json"
	"net"
	"os"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/R7rainz/gomux/internal/proto"
	"github.com/R7rainz/gomux/internal/testutil"
)

// attached dials a fake server that answers hello, then passes every message
// the client sends it to the returned channel, and runs serve if it isn't nil.
func attached(t *testing.T, serve func(c *net.UnixConn)) (*Conn, <-chan proto.Message) {
	t.Helper()
	got := make(chan proto.Message, 16)
	path := fakeServer(t, func(c *net.UnixConn) {
		reply(c, `{"server_version":"test"}`, nil)
		if serve != nil {
			go serve(c)
		}
		for {
			m, err := proto.Read(c)
			if err != nil {
				return
			}
			got <- m
		}
	})
	c, err := Dial(path, "test")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c, got
}

func next(t *testing.T, got <-chan proto.Message) proto.Message {
	t.Helper()
	select {
	case m := <-got:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("the client sent nothing")
		return proto.Message{}
	}
}

// Input reaches the server as events, in the order it arrived.
func TestUpdateSendsInputInOrder(t *testing.T) {
	c, got := attached(t, nil)
	m := &model{conn: c}
	for _, msg := range []tea.Msg{
		tea.KeyPressMsg{Code: 'a', Text: "a"},
		tea.PasteMsg{Content: "pasted\ntext"},
		tea.WindowSizeMsg{Width: 120, Height: 40},
		tea.KeyPressMsg{Code: 'с', Mod: tea.ModCtrl, BaseCode: 'c'},
		tea.KeyPressMsg{Code: '1', Mod: tea.ModAlt | tea.ModShift, ShiftedCode: '!'},
	} {
		m.Update(msg)
	}
	want := []string{
		`input.key {"code":97,"text":"a"}`,
		`input.paste {"text":"pasted\ntext"}`,
		`client.resize {"cols":120,"rows":40}`,
		`input.key {"code":1089,"mod":4,"base":99}`,
		`input.key {"code":49,"mod":3,"shifted":33}`,
	}
	for _, w := range want {
		msg := next(t, got)
		if msg.RequestID != "" {
			t.Errorf("%s carries request ID %q: events get none", msg.Type, msg.RequestID)
		}
		if g := msg.Type + " " + string(msg.Payload); g != w {
			t.Errorf("got  %s\nwant %s", g, w)
		}
	}
}

func TestUpdateQuitsWithHowTheSessionEnded(t *testing.T) {
	for _, c := range []struct {
		msg  tea.Msg
		want string
	}{
		{closedMsg{}, Exited},
		{goneMsg{}, ServerExited},
	} {
		m := &model{}
		_, cmd := m.Update(c.msg)
		if cmd == nil {
			t.Fatalf("%T: doesn't quit", c.msg)
		}
		if _, ok := cmd().(tea.QuitMsg); !ok || m.ended != c.want {
			t.Errorf("%T: ended %q, want %q and quitting", c.msg, m.ended, c.want)
		}
	}
}

func TestViewDrawsTheScreenAndCursor(t *testing.T) {
	m := &model{}
	if v := m.View(); v.Content != "" || v.Cursor != nil || !v.AltScreen {
		t.Fatalf("before any screen: %+v", v)
	}
	s := proto.Screen{Cols: 10, Rows: 2, Lines: []proto.Line{{{Text: "$ ls"}}, {}},
		Cursor: proto.Cursor{X: 4, Y: 0, Shape: proto.CursorBar, Blink: true}}
	m.Update(screenMsg(s))
	v := m.View()
	if v.Content != render(s) {
		t.Errorf("content %q, want %q", v.Content, render(s))
	}
	if !v.AltScreen || v.MouseMode != tea.MouseModeNone || !v.KeyboardEnhancements.ReportAlternateKeys {
		t.Errorf("view settings: alt screen %v, mouse %v, alternate keys %v", v.AltScreen, v.MouseMode, v.KeyboardEnhancements.ReportAlternateKeys)
	}
	if c := v.Cursor; c == nil || c.X != 4 || c.Y != 0 || c.Shape != tea.CursorBar || !c.Blink {
		t.Errorf("cursor %+v", c)
	}

	s.Cursor = proto.Cursor{X: 99, Y: -3}
	m.Update(screenMsg(s))
	if c := m.View().Cursor; c == nil || c.X != 9 || c.Y != 0 {
		t.Errorf("a cursor off the screen is %+v, want clamped to (9, 0)", c)
	}
	s.Cursor.Hidden = true
	m.Update(screenMsg(s))
	if c := m.View().Cursor; c != nil {
		t.Errorf("a hidden cursor is %+v, want none", c)
	}
}

// attach runs Attach with a pipe as the input and no terminal at all, and
// returns how it ended. Without a terminal Bubble Tea knows no window size and
// draws nothing; drawing is checked end to end in cmd/gomux, in a PTY.
func attach(t *testing.T, c *Conn) string {
	t.Helper()
	in, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	defer w.Close()
	var out testutil.Buffer
	ended := make(chan string, 1)
	go func() {
		e, err := c.Attach(in, &out)
		if err != nil {
			t.Error(err)
		}
		ended <- e
	}()
	select {
	case e := <-ended:
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("Attach didn't return")
		return ""
	}
}

func TestAttachRunsUntilTheSessionCloses(t *testing.T) {
	c, _ := attached(t, func(c *net.UnixConn) {
		b, _ := json.Marshal(proto.Screen{Cols: 20, Rows: 1, Lines: []proto.Line{{{Text: "hello"}}}})
		_ = proto.Write(c, proto.Message{Version: proto.Version, Type: proto.TypePaneScreen, Payload: b})
		_ = proto.Write(c, proto.Message{Version: proto.Version, Type: proto.TypeSessionClosed})
	})
	if ended := attach(t, c); ended != Exited {
		t.Errorf("ended %q, want %q", ended, Exited)
	}
}

func TestAttachEndsWhenTheServerGoes(t *testing.T) {
	c, _ := attached(t, func(c *net.UnixConn) { c.Close() })
	if ended := attach(t, c); ended != ServerExited {
		t.Errorf("ended %q, want %q", ended, ServerExited)
	}
}
