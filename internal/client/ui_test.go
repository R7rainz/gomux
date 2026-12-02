package client

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"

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

// screenEvent sends a screen showing text, with a pane's default cursor (a
// blinking block), which leaves the terminal's own cursor style alone.
func screenEvent(c *net.UnixConn, text string) {
	b, _ := json.Marshal(proto.Screen{Cols: 20, Rows: 5, Lines: []proto.Line{{{Text: text}}}, Cursor: proto.Cursor{Blink: true}})
	_ = proto.Write(c, proto.Message{Version: proto.Version, Type: proto.TypePaneScreen, Payload: b})
}

// terminal stands in for the user's terminal: Attach runs on the tty side of
// a PTY, and the test types into its other side and keeps what Attach
// writes there. Unless mute, it answers the device-attributes query at once,
// as every terminal does.
type terminal struct {
	tty, ptmx *os.File
	out       testutil.Buffer
}

func newTerminal(t *testing.T, mute bool) *terminal {
	t.Helper()
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	if err := pty.Setsize(ptmx, &pty.Winsize{Cols: 20, Rows: 5}); err != nil {
		t.Fatal(err)
	}
	tm := &terminal{tty: tty, ptmx: ptmx}
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 32<<10)
		answered := mute
		for {
			n, err := ptmx.Read(buf)
			tm.out.Write(buf[:n])
			if !answered && strings.Contains(tm.out.String(), ansi.RequestPrimaryDeviceAttributes) {
				answered = true
				_, _ = ptmx.WriteString("\x1b[?62;22c")
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		// Ultraviolet's input goroutine stays in read() after Stop, until a
		// byte comes (it exits then); a pending read keeps tty from closing.
		_, _ = ptmx.WriteString("\n")
		tty.Close() // ends the reader above
		<-done
		ptmx.Close()
	})
	return tm
}

// attach runs Attach on the terminal and returns how it ended. If the test
// ends first, it drops the connection and waits for Attach to return, which
// it must before the terminal can close.
func (tm *terminal) attach(t *testing.T, c *Conn) <-chan string {
	ended := make(chan string, 1)
	returned := make(chan struct{})
	go func() {
		defer close(returned)
		e, err := c.Attach(tm.tty, tm.tty, []string{"TERM=xterm-256color"})
		if err != nil {
			t.Error(err)
		}
		ended <- e
	}()
	t.Cleanup(func() {
		c.Close()
		<-returned
	})
	return ended
}

func (tm *terminal) waitFor(t *testing.T, s string) {
	t.Helper()
	testutil.Eventually(t, 5*time.Second, "the terminal to get "+s, func() bool { return strings.Contains(tm.out.String(), s) })
}

func waitEnded(t *testing.T, ended <-chan string) string {
	t.Helper()
	select {
	case e := <-ended:
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("Attach didn't return")
		return ""
	}
}

// Input reaches the server as events, in the order it was typed.
func TestAttachSendsInputInOrder(t *testing.T) {
	c, got := attached(t, nil)
	tm := newTerminal(t, false)
	tm.attach(t, c)
	steps := []struct {
		typed string // as the terminal sends it; "" to resize it instead
		want  string
	}{
		{"", `client.resize {"cols":20,"rows":5}`}, // the size at start
		{"a", `input.key {"code":97,"text":"a"}`},
		{"\x1b[200~pasted\ntext\x1b[201~", `input.paste {"text":"pasted\ntext"}`},
		{"\x1b[1089::99;5u", `input.key {"code":1089,"mod":4,"shifted":99,"base":99}`}, // ctrl+с, its US key c (kitty's protocol)
		{"\x1b[49:33;4u", `input.key {"code":49,"mod":3,"shifted":33}`},                // alt+shift+1, shifted !
		{"\x1b", `input.key {"code":27}`},                                              // Escape alone, after the escape delay
		{"resize", `client.resize {"cols":30,"rows":8}`},
	}
	for _, s := range steps {
		switch s.typed {
		case "":
		case "resize":
			if err := pty.Setsize(tm.ptmx, &pty.Winsize{Cols: 30, Rows: 8}); err != nil {
				t.Fatal(err)
			}
			_ = syscall.Kill(os.Getpid(), syscall.SIGWINCH) // the kernel signals only the tty's own processes
		default:
			if _, err := tm.ptmx.WriteString(s.typed); err != nil {
				t.Fatal(err)
			}
		}
		msg := next(t, got)
		if msg.RequestID != "" {
			t.Errorf("%s carries request ID %q: events get none", msg.Type, msg.RequestID)
		}
		if g := msg.Type + " " + string(msg.Payload); g != s.want {
			t.Errorf("after %q: got %s, want %s", s.typed, g, s.want)
		}
	}
}

// Every way an attached session ends gives the terminal back as it was: the
// keyboard flags popped on the alternate screen that pushed them, the main
// screen back with the cursor where it was, and nothing written after that,
// such as ultraviolet's move to the bottom row.
func TestAttachEndsAndRestoresTheTerminal(t *testing.T) {
	restored := ansi.ResetModifyOtherKeys + ansi.PopKittyKeyboard(1) +
		ansi.ResetModeAltScreenSaveCursor + ansi.ResetModeBracketedPaste + ansi.ShowCursor
	cases := []struct {
		name string
		end  func(c *net.UnixConn) // after the screen is drawn
		want string
	}{
		{"the session closes", func(c *net.UnixConn) {
			_ = proto.Write(c, proto.Message{Version: proto.Version, Type: proto.TypeSessionClosed})
		}, Exited},
		{"the server goes", func(c *net.UnixConn) { c.Close() }, ServerExited},
		{"the client is told to stop", func(*net.UnixConn) {
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM) // Attach catches it
		}, Terminated},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			drawnc := make(chan struct{})
			c, _ := attached(t, func(c *net.UnixConn) {
				screenEvent(c, "hello")
				<-drawnc
				tc.end(c)
			})
			tm := newTerminal(t, false)
			ended := tm.attach(t, c)
			tm.waitFor(t, "hello")
			close(drawnc)
			if e := waitEnded(t, ended); e != tc.want {
				t.Errorf("ended %q, want %q", e, tc.want)
			}
			out := tm.out.String()
			if !strings.Contains(out, ansi.SetModeAltScreenSaveCursor) {
				t.Error("never entered the alternate screen")
			}
			// The PTY reader may lag behind Attach's last write.
			testutil.Eventually(t, 5*time.Second, "the terminal restored", func() bool {
				return strings.HasSuffix(tm.out.String(), restored)
			})
		})
	}
}

// Nothing is drawn until the terminal has answered Attach's queries, and a
// terminal that never answers is drawn on anyway, after answerWait.
func TestAttachDrawsOnATerminalThatNeverAnswers(t *testing.T) {
	c, _ := attached(t, func(c *net.UnixConn) { screenEvent(c, "hello") })
	tm := newTerminal(t, true)
	start := time.Now()
	tm.attach(t, c)
	tm.waitFor(t, "hello")
	if d := time.Since(start); d < answerWait {
		t.Errorf("drew after %v, before the terminal answered or %v passed", d, answerWait)
	}
}

// restore undoes exactly what was done to the terminal.
func TestRestoreUndoesWhatWasSet(t *testing.T) {
	ready := ansi.ResetModifyOtherKeys + ansi.PopKittyKeyboard(1) + ansi.ResetModeAltScreenSaveCursor + ansi.ResetModeBracketedPaste
	cases := []struct {
		name string
		set  func(v *view)
		want string
	}{
		{"before the terminal answered", func(v *view) { v.ready = false }, ansi.ShowCursor},
		{"after", func(*view) {}, ready + ansi.ShowCursor},
		{"a cursor style set by the pane", func(v *view) { v.scr.SetCursorStyle(uv.CursorBar, true) },
			ansi.ResetModifyOtherKeys + ansi.PopKittyKeyboard(1) + ansi.SetCursorStyle(0) +
				ansi.ResetModeAltScreenSaveCursor + ansi.ResetModeBracketedPaste + ansi.ShowCursor},
		{"grapheme widths turned on", func(v *view) { v.unicodeCore = true }, ready + ansi.ResetModeUnicodeCore + ansi.ShowCursor},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := &view{scr: uv.NewTerminalScreen(io.Discard, nil), ready: true}
			c.set(v)
			if got := v.restore(); got != c.want {
				t.Errorf("got  %q\nwant %q", got, c.want)
			}
		})
	}
}
