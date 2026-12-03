package client

import (
	"encoding/json"
	"io"
	"net"
	"os"
	"slices"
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
// writes there. It answers the device-attributes query after answer, as
// every terminal does, or not at all if answer is never.
type terminal struct {
	tty, ptmx *os.File
	out       testutil.Buffer
}

const never = -1

const da1Answer = "\x1b[?62;22c"

func newTerminal(t *testing.T, answer time.Duration) *terminal {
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
		answered := answer == never
		for {
			n, err := ptmx.Read(buf)
			tm.out.Write(buf[:n])
			if !answered && strings.Contains(tm.out.String(), ansi.RequestPrimaryDeviceAttributes) {
				answered = true
				time.AfterFunc(answer, func() { _, _ = ptmx.WriteString(da1Answer) }) // a slow link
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
func (tm *terminal) attach(t *testing.T, c *Conn) <-chan Ended {
	ended := make(chan Ended, 1)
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

func waitEnded(t *testing.T, ended <-chan Ended) Ended {
	t.Helper()
	select {
	case e := <-ended:
		return e
	case <-time.After(10 * time.Second):
		t.Fatal("Attach didn't return")
		return Ended{}
	}
}

// Input reaches the server as events, in the order it was typed.
func TestAttachSendsInputInOrder(t *testing.T) {
	c, got := attached(t, nil)
	tm := newTerminal(t, 0)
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
		want Ended
	}{
		{"the session closes", func(c *net.UnixConn) {
			_ = proto.Write(c, proto.Message{Version: proto.Version, Type: proto.TypeSessionClosed})
		}, Ended{How: Exited}},
		{"the server detaches it", func(c *net.UnixConn) {
			_ = proto.Write(c, proto.Message{Version: proto.Version, Type: proto.TypeSessionDetached, Payload: []byte(`{"name":"api"}`)})
		}, Ended{How: Detached, Session: "api"}},
		{"the server goes", func(c *net.UnixConn) { c.Close() }, Ended{How: ServerExited}},
		{"the client is told to stop", func(*net.UnixConn) {
			_ = syscall.Kill(os.Getpid(), syscall.SIGTERM) // Attach catches it
		}, Ended{How: Terminated}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			drawnc := make(chan struct{})
			c, _ := attached(t, func(c *net.UnixConn) {
				screenEvent(c, "hello")
				<-drawnc
				tc.end(c)
			})
			tm := newTerminal(t, 0)
			ended := tm.attach(t, c)
			tm.waitFor(t, "hello")
			close(drawnc)
			if e := waitEnded(t, ended); e != tc.want {
				t.Errorf("ended %+v, want %+v", e, tc.want)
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
// terminal that never answers is drawn on anyway, after answerWait. From
// then on, a late answer about grapheme widths (mode 2027) changes nothing:
// ultraviolet would take it on its own goroutine, writing to the screen this
// one draws on.
func TestAttachDrawsOnATerminalThatNeverAnswers(t *testing.T) {
	c, got := attached(t, func(c *net.UnixConn) { screenEvent(c, "hello") })
	tm := newTerminal(t, never)
	start := time.Now()
	tm.attach(t, c)
	tm.waitFor(t, "hello")
	if d := time.Since(start); d < answerWait {
		t.Errorf("drew after %v, before the terminal answered or %v passed", d, answerWait)
	}

	// Ultraviolet handles input in order, so once z arrives, the answer
	// before it has been handled.
	if _, err := tm.ptmx.WriteString("\x1b[?2027;2$yz"); err != nil {
		t.Fatal(err)
	}
	for m := next(t, got); m.Type != proto.TypeInputKey; m = next(t, got) {
	}
	if strings.Contains(tm.out.String(), ansi.SetModeUnicodeCore) {
		t.Error("a late answer turned grapheme widths on")
	}
}

// Answers to Attach's queries that come after the session ended must not
// reach the user's shell: Attach waits for them before giving the terminal
// back, where they would be typed in, and echoed.
func TestAttachWaitsForTheTerminalsAnswers(t *testing.T) {
	c, _ := attached(t, func(c *net.UnixConn) {
		_ = proto.Write(c, proto.Message{Version: proto.Version, Type: proto.TypeSessionClosed})
	})
	tm := newTerminal(t, 300*time.Millisecond)
	if e := waitEnded(t, tm.attach(t, c)); e.How != Exited {
		t.Fatalf("ended %+v, want %q", e, Exited)
	}
	time.Sleep(500 * time.Millisecond) // observation window: a late answer would be echoed in it
	if out := tm.out.String(); strings.Contains(out, da1Answer[2:]) {
		t.Errorf("the answer reached the shell: %q", out[strings.LastIndex(out, ansi.ShowCursor):])
	}
}

// A terminal that fails while Attach starts (here, its output) is given back
// out of raw mode: what is typed is echoed again.
func TestAttachRestoresTheTerminalWhenItCantStart(t *testing.T) {
	c, _ := attached(t, nil)
	// The tty is never closed: ultraviolet's goroutines may still read its
	// descriptor after a failed Start, and nothing waits for them.
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer ptmx.Close()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	r.Close() // writing to w fails
	defer w.Close()
	if _, err := c.Attach(tty, w, []string{"TERM=xterm-256color"}); err == nil {
		t.Fatal("Attach started on a terminal it can't write to")
	}

	if _, err := ptmx.WriteString("echo-check\n"); err != nil {
		t.Fatal(err)
	}
	var echo testutil.Buffer
	go func() {
		buf := make([]byte, 256)
		for !strings.Contains(echo.String(), "echo-check") {
			n, err := ptmx.Read(buf)
			echo.Write(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	testutil.Eventually(t, 5*time.Second, "what was typed to be echoed", func() bool {
		return strings.Contains(echo.String(), "echo-check")
	})
}

// The prefix key is gomux's: the key after it is a command, or the prefix
// again, typed once. Nothing else is held back, and pastes never are.
func TestPrefixKey(t *testing.T) {
	const backtick = `input.key {"code":96,"text":"` + "`" + `"}`
	cases := []struct {
		name  string
		typed string // as the terminal sends it
		want  []string
	}{
		{"pressed twice types it", "``", []string{backtick}},
		{"then d detaches", "`d", []string{"client.detach "}},
		{"then Escape cancels", "`\x1b[27u" + "a", []string{`input.key {"code":97,"text":"a"}`}}, // kitty's unambiguous Escape
		{"then an unbound key cancels, untyped", "`x", nil},
		{"with Alt is typed", "\x1b[96;3u", []string{`input.key {"code":96,"mod":2}`}},
		{"with Caps Lock is still the prefix", "\x1b[96;65ux", nil},
		{"in a paste is pasted", "\x1b[200~a`b\x1b[201~", []string{`input.paste {"text":"a` + "`" + `b"}`}},
		{"then a paste cancels it", "`\x1b[200~x\x1b[201~d", []string{`input.paste {"text":"x"}`, `input.key {"code":100,"text":"d"}`}},
		{"not followed by d, d is typed", "a`" + "`d", []string{`input.key {"code":97,"text":"a"}`, backtick, `input.key {"code":100,"text":"d"}`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, got := attached(t, nil)
			tm := newTerminal(t, 0)
			tm.attach(t, c)
			if m := next(t, got); m.Type != proto.TypeClientResize {
				t.Fatalf("first message %s, want the size", m.Type)
			}
			// z marks the end: it is typed whatever came before.
			if _, err := tm.ptmx.WriteString(tc.typed + "z"); err != nil {
				t.Fatal(err)
			}
			var sent []string
			for m := next(t, got); string(m.Payload) != `{"code":122,"text":"z"}`; m = next(t, got) {
				sent = append(sent, m.Type+" "+string(m.Payload))
			}
			if !slices.Equal(sent, tc.want) {
				t.Errorf("typed %q: sent %q, want %q", tc.typed, sent, tc.want)
			}
		})
	}
}

// The message printed once the terminal is restored names the session the
// terminal was detached from, without control characters.
func TestEndedMessages(t *testing.T) {
	cases := []struct {
		e    Ended
		want string
	}{
		{Ended{How: Exited}, "exited"},
		{Ended{How: ServerExited}, "server exited"},
		{Ended{How: Detached, Session: "main"}, "detached (from session main)"},
		{Ended{How: Detached}, "detached"}, // a server that didn't say which
		{Ended{How: Detached, Session: "a\x1b[2Jb\u009b"}, "detached (from session a[2Jb)"},
	}
	for _, c := range cases {
		if got := c.e.String(); got != c.want {
			t.Errorf("%+v: got %q, want %q", c.e, got, c.want)
		}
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
		{"a cursor style sent, even a blinking block", func(v *view) { v.styled = true },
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

// Synchronized output is used where the terminal supports it and it is not
// already on for someone else; grapheme widths are turned off at the end
// only if ultraviolet turned them on.
func TestModeReports(t *testing.T) {
	cases := []struct {
		report                uv.ModeReportEvent
		wantSync, wantUnicode bool
	}{
		{uv.ModeReportEvent{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeReset}, true, false},
		{uv.ModeReportEvent{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModePermanentlySet}, true, false},
		{uv.ModeReportEvent{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeSet}, false, false},
		{uv.ModeReportEvent{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeNotRecognized}, false, false},
		{uv.ModeReportEvent{Mode: ansi.ModeUnicodeCore, Value: ansi.ModeReset}, false, true},
		{uv.ModeReportEvent{Mode: ansi.ModeUnicodeCore, Value: ansi.ModeSet}, false, false},
	}
	for _, c := range cases {
		v := &view{}
		v.mode(c.report)
		if v.sync != c.wantSync || v.unicodeCore != c.wantUnicode {
			t.Errorf("mode %d reported %d: sync %v, grapheme widths ours %v; want %v, %v",
				c.report.Mode, c.report.Value, v.sync, v.unicodeCore, c.wantSync, c.wantUnicode)
		}
	}
}
