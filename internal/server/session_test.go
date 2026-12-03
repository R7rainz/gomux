package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/R7rainz/gomux/internal/proto"
	"github.com/R7rainz/gomux/internal/testutil"
)

// attached is a client with a goroutine reading everything the server sends.
type attached struct {
	t       *testing.T
	c       *net.UnixConn
	lastID  int
	replies chan proto.Message
	closed  chan struct{} // the server closed the connection

	mu       sync.Mutex
	screen   proto.Screen
	screens  int      // screens received
	events   []string // other events' types
	detached []string // the names session.detached events carried
}

// connect dials the server and says hello.
func connect(t *testing.T, path string) *attached {
	t.Helper()
	a := &attached{t: t, c: dial(t, path), lastID: 1, replies: make(chan proto.Message, 8), closed: make(chan struct{})}
	hello(t, a.c)
	go a.read()
	return a
}

func (a *attached) read() {
	defer close(a.closed)
	for {
		m, err := proto.Read(a.c)
		if err != nil {
			return
		}
		switch {
		case m.RequestID != "":
			a.replies <- m
		case m.Type == proto.TypePaneScreen:
			var s proto.Screen
			if json.Unmarshal(m.Payload, &s) == nil {
				a.mu.Lock()
				a.screen, a.screens = s, a.screens+1
				a.mu.Unlock()
			}
		default:
			var sn proto.SessionName
			a.mu.Lock()
			a.events = append(a.events, m.Type)
			if m.Type == proto.TypeSessionDetached && json.Unmarshal(m.Payload, &sn) == nil {
				a.detached = append(a.detached, sn.Name)
			}
			a.mu.Unlock()
		}
	}
}

func (a *attached) request(typ string, payload any) proto.Message {
	a.t.Helper()
	r, err := a.try(typ, payload)
	if err != nil {
		a.t.Fatal(err)
	}
	return r
}

// try is request for other goroutines than the test's: it returns what went
// wrong instead of failing the test. The reply may still carry an error.
func (a *attached) try(typ string, payload any) (proto.Message, error) {
	a.lastID++
	m := proto.Message{Version: proto.Version, Type: typ, RequestID: strconv.Itoa(a.lastID)}
	if payload != nil {
		m.Payload = mustJSON(payload)
	}
	if err := proto.Write(a.c, m); err != nil {
		return proto.Message{}, err
	}
	select {
	case r := <-a.replies:
		if r.Type != typ || r.RequestID != m.RequestID {
			return r, fmt.Errorf("reply %+v does not match request %+v", r, m)
		}
		return r, nil
	case <-time.After(10 * time.Second):
		return proto.Message{}, fmt.Errorf("no reply to %s", typ)
	}
}

// replyError is what went wrong with a request sent with try, if anything.
func replyError(r proto.Message, err error) error {
	if err == nil && r.Error != nil {
		return r.Error
	}
	return err
}

func (a *attached) event(typ string, payload any) {
	a.t.Helper()
	if err := proto.Write(a.c, proto.Message{Version: proto.Version, Type: typ, Payload: mustJSON(payload)}); err != nil {
		a.t.Fatal(err)
	}
}

// run types line and Enter as key events.
func (a *attached) run(line string) {
	a.t.Helper()
	for _, r := range line {
		a.event(proto.TypeInputKey, proto.Key{Code: r, Text: string(r)})
	}
	a.event(proto.TypeInputKey, proto.Key{Code: '\r'})
}

func (a *attached) text() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return testutil.ScreenText(a.screen)
}

func (a *attached) waitLine(want string) {
	a.t.Helper()
	testutil.Eventually(a.t, 10*time.Second, "a screen line reading "+want, func() bool {
		return slices.Contains(strings.Split(a.text(), "\n"), want)
	})
}

func (a *attached) waitPrompt() {
	a.t.Helper()
	testutil.Eventually(a.t, 10*time.Second, "a prompt", func() bool { return strings.TrimSpace(a.text()) != "" })
}

func (a *attached) waitEvent(typ string) {
	a.t.Helper()
	testutil.Eventually(a.t, 10*time.Second, "a "+typ+" event", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return slices.Contains(a.events, typ)
	})
}

// detachNow detaches a, as the prefix key does, and waits for the server to
// confirm it with name.
func (a *attached) detachNow(name string) {
	a.t.Helper()
	a.mu.Lock()
	n := len(a.detached)
	a.mu.Unlock()
	a.event(proto.TypeClientDetach, nil)
	testutil.Eventually(a.t, 10*time.Second, "detached from "+name, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return len(a.detached) > n && a.detached[n] == name
	})
}

// waitDetached waits for a session.detached event naming name.
func (a *attached) waitDetached(name string) {
	a.t.Helper()
	testutil.Eventually(a.t, 10*time.Second, "detached from "+name, func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return slices.Contains(a.detached, name)
	})
}

func (a *attached) list() []proto.SessionInfo {
	a.t.Helper()
	var l proto.SessionList
	if r := a.request(proto.TypeSessionList, nil); r.Error != nil || json.Unmarshal(r.Payload, &l) != nil {
		a.t.Fatalf("session.list reply %+v", r)
	}
	return l.Sessions
}

// shellEnv is a minimal client environment with /bin/sh as the shell, plus
// extra.
func shellEnv(t *testing.T, extra ...string) []string {
	return append([]string{"SHELL=/bin/sh", "PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}, extra...)
}

func newReq(t *testing.T, name string) proto.SessionNew {
	return proto.SessionNew{Name: name, Dir: t.TempDir(), Cols: 80, Rows: 24, Env: shellEnv(t)}
}

// attach connects and creates a session with req, failing the test on error.
func attach(t *testing.T, path string, req proto.SessionNew) *attached {
	t.Helper()
	a := connect(t, path)
	if r := a.request(proto.TypeSessionNew, req); r.Error != nil {
		t.Fatalf("session.new: %v", r.Error)
	}
	return a
}

func TestSessionRunsAShell(t *testing.T) {
	r := start(t)
	a := connect(t, r.path)
	reply := a.request(proto.TypeSessionNew, newReq(t, "api"))
	var nr proto.SessionNewReply
	if reply.Error != nil || json.Unmarshal(reply.Payload, &nr) != nil || nr.Name != "api" {
		t.Fatalf("session.new reply %+v", reply)
	}
	a.waitPrompt()
	a.run(`echo AB""CD`) // only real output reads ABCD
	a.waitLine("ABCD")
}

func TestPaneEnvironment(t *testing.T) {
	r := start(t)
	req := newReq(t, "")
	req.Cols, req.Rows = 200, 30
	req.Env = shellEnv(t, "MY_VAR=kept", "TERM=xterm-ghostty", "COLORTERM=24bit", "TERM_PROGRAM=ghostty",
		"TERM_PROGRAM_VERSION=1.2", "TERMINFO=/ghostty/terminfo", "GHOSTTY_RESOURCES_DIR=/ghostty", "GOMUX=/old.sock", "GOMUX_PANE=99")
	a := attach(t, r.path, req)
	a.waitPrompt()
	cases := []struct{ name, want string }{
		{"MY_VAR", "kept"},
		{"TERM", "xterm-256color"},
		{"COLORTERM", "truecolor"},
		{"TERM_PROGRAM", "gomux"},
		{"TERM_PROGRAM_VERSION", ""},
		{"TERMINFO", ""},
		{"GHOSTTY_RESOURCES_DIR", ""},
		{"GOMUX", r.path},
		{"GOMUX_PANE", "1"},
	}
	var cmd strings.Builder
	cmd.WriteString(`printf '%s=[%s]\n'`)
	for _, c := range cases {
		cmd.WriteString(" " + c.name + ` "$` + c.name + `"`)
	}
	a.run(cmd.String())
	for _, c := range cases {
		a.waitLine(c.name + "=[" + c.want + "]")
	}
}

func TestShellChoice(t *testing.T) {
	notExec := t.TempDir() + "/sh"
	if err := os.WriteFile(notExec, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// want is the shell's $0 and its $SHELL, which names the shell it is.
	cases := []struct{ name, shell, want string }{
		{"$SHELL unset", "", "[-sh] [/bin/sh]"},
		{"relative", "SHELL=sh", "[-sh] [/bin/sh]"},
		{"missing", "SHELL=/no/such/shell", "[-sh] [/bin/sh]"},
		{"not executable", "SHELL=" + notExec, "[-sh] [/bin/sh]"},
		{"a directory", "SHELL=/", "[-sh] [/bin/sh]"},
	}
	if bash, err := exec.LookPath("bash"); err == nil && strings.HasPrefix(bash, "/") {
		cases = append(cases, struct{ name, shell, want string }{"$SHELL is used", "SHELL=" + bash, "[-bash] [" + bash + "]"})
	}
	r := start(t)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			req := newReq(t, c.name)
			req.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir()}
			if c.shell != "" {
				req.Env = append(req.Env, c.shell)
			}
			a := attach(t, r.path, req)
			a.waitPrompt()
			a.run(`echo "[$0] [$SHELL]"`) // a login shell's $0 starts with "-"
			a.waitLine(c.want)
		})
	}
}

func TestSessionNewErrors(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, "taken"))
	mod := func(f func(*proto.SessionNew)) proto.SessionNew { req := newReq(t, "x"); f(&req); return req }
	cases := []struct {
		name    string
		payload any
		code    string
	}{
		{"payload of the wrong type", 42, proto.CodeBadRequest},
		{"no payload", nil, proto.CodeBadRequest},
		{"control character in the name", mod(func(r *proto.SessionNew) { r.Name = "a\x1b[2Jb" }), proto.CodeBadRequest},
		{"name too long", mod(func(r *proto.SessionNew) { r.Name = strings.Repeat("x", maxNameLen+1) }), proto.CodeBadRequest},
		{"relative directory", mod(func(r *proto.SessionNew) { r.Dir = "src" }), proto.CodeBadRequest},
		{"missing directory", mod(func(r *proto.SessionNew) { r.Dir = "/no/such/dir" }), proto.CodeFailed},
		{"name taken", mod(func(r *proto.SessionNew) { r.Name = "taken" }), proto.CodeFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b := connect(t, r.path)
			reply := b.request(proto.TypeSessionNew, c.payload)
			if reply.Error == nil || reply.Error.Code != c.code {
				t.Fatalf("got %+v, want error %s", reply, c.code)
			}
			if l := b.list(); len(l) != 1 || l[0].Name != "taken" {
				t.Fatalf("sessions %+v, want only taken", l)
			}
		})
	}
	a.list() // the first client is unaffected
}

func TestDefaultNamesAreLowestFreeNumbers(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, ""))
	b := attach(t, r.path, newReq(t, ""))
	if got := names(a.list()); !slices.Equal(got, []string{"0", "1"}) {
		t.Fatalf("sessions %v, want [0 1]", got)
	}
	a.waitPrompt()
	a.run("exit")
	a.waitEvent(proto.TypeSessionClosed)
	attach(t, r.path, newReq(t, ""))
	if got := names(b.list()); !slices.Equal(got, []string{"1", "0"}) {
		t.Fatalf("sessions %v, want [1 0]", got)
	}
}

func names(l []proto.SessionInfo) []string {
	var n []string
	for _, s := range l {
		n = append(n, s.Name)
	}
	return n
}

func TestSizesAreClamped(t *testing.T) {
	r := start(t)
	req := newReq(t, "")
	req.Cols, req.Rows = 100000, 0
	a := attach(t, r.path, req)
	size := func() (int, int) { a.mu.Lock(); defer a.mu.Unlock(); return a.screen.Cols, a.screen.Rows }
	testutil.Eventually(t, 10*time.Second, "a 1000x1 screen", func() bool { c, r := size(); return c == maxCols && r == 1 })
	a.event(proto.TypeClientResize, proto.Size{Cols: -5, Rows: 100000})
	testutil.Eventually(t, 10*time.Second, "a 1x500 screen", func() bool { c, r := size(); return c == 1 && r == maxRows })
}

func TestResizeReachesTheShell(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, ""))
	a.waitPrompt()
	a.event(proto.TypeClientResize, proto.Size{Cols: 100, Rows: 30})
	a.run("stty size")
	a.waitLine("30 100")
}

func TestPasteReachesTheShell(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, ""))
	a.waitPrompt()
	a.event(proto.TypeInputPaste, proto.Paste{Text: "echo PA\"\"STE\n"}) // the line break is sent as Enter
	a.waitLine("PASTE")
}

func TestUnusableEventsAreIgnored(t *testing.T) {
	r := start(t)
	a := connect(t, r.path)
	a.event(proto.TypeInputKey, proto.Key{Code: 'x', Text: "x"}) // not attached yet
	a.event("no.such", struct{}{})
	a.list() // still served
	if r := a.request(proto.TypeSessionNew, newReq(t, "")); r.Error != nil {
		t.Fatal(r.Error)
	}
	a.waitPrompt()
	a.event("no.such", struct{}{})
	a.event(proto.TypeInputKey, "not a key")
	a.event(proto.TypeClientResize, 42)
	a.run(`echo AB""CD`)
	a.waitLine("ABCD")
}

func TestScreensAreRateLimited(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, ""))
	a.waitPrompt()
	a.run("yes")
	count := func() int { a.mu.Lock(); defer a.mu.Unlock(); return a.screens }
	testutil.Eventually(t, 10*time.Second, "y on the screen", func() bool { return strings.Contains(a.text(), "y\ny\n") })
	// An observation window (CLAUDE.md §15): the pane changes nonstop for a
	// second, which must cost at most about 60 screens.
	before := count()
	time.Sleep(time.Second)
	if n := count() - before; n > 65 || n < 2 {
		t.Fatalf("%d screens in a second of nonstop output, want 2 to about 60", n)
	}
	a.event(proto.TypeInputKey, proto.Key{Code: 'c', Mod: 4}) // ctrl+c
}

// A client that stops reading must not slow the server, other clients, or
// its own pane (CLAUDE.md §6.3).
func TestSlowClientHurtsNoOne(t *testing.T) {
	r := start(t)
	slow := dial(t, r.path)
	hello(t, slow)
	reply := roundTrip(t, slow, proto.Message{Version: proto.Version, Type: proto.TypeSessionNew, RequestID: "2", Payload: mustJSON(newReq(t, "slow"))})
	if reply.Error != nil {
		t.Fatal(reply.Error)
	}
	// From here on, slow never reads. Its pane floods screens at it.
	for _, r := range "yes\r" {
		if err := proto.Write(slow, proto.Message{Version: proto.Version, Type: proto.TypeInputKey, Payload: mustJSON(proto.Key{Code: r, Text: string(r)})}); err != nil {
			t.Fatal(err)
		}
	}
	other := attach(t, r.path, newReq(t, "other"))
	other.waitPrompt()
	for range 5 {
		start := time.Now()
		l := other.list()
		if d := time.Since(start); d > 2*time.Second {
			t.Fatalf("session.list took %v while a client wasn't reading", d)
		}
		if len(l) != 2 {
			t.Fatalf("sessions %+v, want both", l)
		}
		// An observation window (CLAUDE.md §15): the flood goes on, and the
		// next list must still answer promptly.
		time.Sleep(200 * time.Millisecond)
	}
	other.run(`echo AB""CD`)
	other.waitLine("ABCD")
}

func TestDisconnectKeepsSession(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, "api"))
	b := connect(t, r.path)
	if l := b.list(); len(l) != 1 || l[0].Attached != 1 || time.Since(l[0].Created) > time.Minute {
		t.Fatalf("sessions %+v, want api, attached, created just now", l)
	}
	a.c.Close()
	testutil.Eventually(t, 10*time.Second, "api listed with no client", func() bool {
		l := b.list()
		return len(l) == 1 && l[0].Name == "api" && l[0].Attached == 0
	})
}

func TestSessionEndsWithItsShellAndServerWithTheLast(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, "a"))
	b := attach(t, r.path, newReq(t, "b"))
	a.waitPrompt()
	a.run("exit")
	a.waitEvent(proto.TypeSessionClosed)
	if got := names(b.list()); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("sessions %v, want [b]", got)
	}
	b.waitPrompt()
	b.run("exit")
	b.waitEvent(proto.TypeSessionClosed)
	select {
	case err := <-r.done:
		if err != nil {
			t.Fatal(err)
		}
		r.done <- nil // for the cleanup's receive
	case <-time.After(10 * time.Second):
		t.Fatal("the server didn't stop after its last session ended")
	}
	gone(t, r.path)
	<-b.closed
}

func TestKillServerKillsEveryPane(t *testing.T) {
	r := start(t)
	var pids []int
	for _, name := range []string{"a", "b"} {
		a := attach(t, r.path, newReq(t, name))
		a.waitPrompt()
		a.run(`echo "pid=$$"`)
		pids = append(pids, shellPID(t, a))
	}
	c := dial(t, r.path)
	hello(t, c)
	roundTrip(t, c, proto.Message{Version: proto.Version, Type: proto.TypeServerKill, RequestID: "2"})
	closed(t, c)
	for _, pid := range pids { // a pane's pid is its process group's ID
		if err := syscall.Kill(-pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("process group %d still exists after kill-server returned: %v", pid, err)
		}
	}
}

// A connection that finishes its handshake during shutdown can't be
// registered any more. It must still close only once the panes are gone, as
// every other connection does (CLAUDE.md §6.3).
func TestLateConnectionClosesOnlyAfterPanesDie(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, ""))
	a.waitPrompt()
	a.run(`trap '' HUP; echo "pid=$$"`) // ignores the hang-up, so Kill takes its 2 s grace
	pid := shellPID(t, a)
	late := dial(t, r.path)
	other := dial(t, r.path)
	hello(t, other) // accepted in order, so late is accepted too
	r.cancel()
	hello(t, late) // completes while the loop is killing panes
	closed(t, late)
	if err := syscall.Kill(-pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("the connection closed while the pane's process group %d still existed: %v", pid, err)
	}
}

// shellPID waits for a line "pid=N" on a's screen and returns N.
func shellPID(t *testing.T, a *attached) int {
	t.Helper()
	var pid int
	testutil.Eventually(t, 10*time.Second, "the shell's pid", func() bool {
		m := regexp.MustCompile(`(?m)^pid=(\d+)$`).FindStringSubmatch(a.text())
		if m != nil {
			pid, _ = strconv.Atoi(m[1])
		}
		return pid > 1
	})
	return pid
}

// Variables naming the terminal (or multiplexer) the client runs in would
// make programs in a pane use features or paths that aren't there
// (CLAUDE.md §1, §6.6). The user's own variables stay.
func TestPaneEnvDropsOuterTerminalIdentity(t *testing.T) {
	outer := []string{
		"ITERM_SESSION_ID", "ITERM_PROFILE", "LC_TERMINAL", "LC_TERMINAL_VERSION", "TERM_SESSION_ID",
		"KITTY_WINDOW_ID", "KITTY_PID", "KITTY_PUBLIC_KEY",
		"WEZTERM_PANE", "WEZTERM_UNIX_SOCKET", "WEZTERM_EXECUTABLE",
		"ALACRITTY_WINDOW_ID", "ALACRITTY_SOCKET", "VTE_VERSION", "KONSOLE_VERSION",
		"WT_SESSION", "WT_PROFILE_ID", "TMUX", "TMUX_PANE", "STY",
		"ZELLIJ", "ZELLIJ_SESSION_NAME", "ZELLIJ_PANE_ID", "GHOSTTY_BIN_DIR",
	}
	var env []string
	for _, k := range outer {
		env = append(env, k+"=x")
	}
	env = append(env, "ZELLIJ_CONFIG_DIR=/cfg", "HOME=/home/u")
	got := paneEnv(env, "/bin/sh", "/s.sock", 1)
	for _, kv := range got {
		k, _, _ := strings.Cut(kv, "=")
		if slices.Contains(outer, k) {
			t.Errorf("%s reached the pane", k)
		}
	}
	for _, keep := range []string{"ZELLIJ_CONFIG_DIR=/cfg", "HOME=/home/u"} {
		if !slices.Contains(got, keep) {
			t.Errorf("%s was dropped", keep)
		}
	}
}

// attachReq attaches a to a session by name (empty: the one used last), at
// 80x24, and returns the reply.
func (a *attached) attachReq(name string) proto.Message {
	a.t.Helper()
	return a.request(proto.TypeSessionAttach, proto.SessionAttach{Name: name, Cols: 80, Rows: 24})
}

// attachedName is the session name in a successful attach or new reply.
func attachedName(t *testing.T, r proto.Message) string {
	t.Helper()
	var reply proto.SessionNewReply
	if r.Error != nil || json.Unmarshal(r.Payload, &reply) != nil {
		t.Fatalf("attach reply %+v", r)
	}
	return reply.Name
}

// A session lives on after its terminal goes, and attaching shows it as it
// is now and takes the new terminal's input.
func TestAttachShowsTheSessionAsItIs(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, "api"))
	a.waitPrompt()
	a.run(`echo MAR""KER`)
	a.waitLine("MARKER")
	a.c.Close()
	b := connect(t, r.path)
	if name := attachedName(t, b.attachReq("api")); name != "api" {
		t.Fatalf("attached to %q, want api", name)
	}
	b.waitLine("MARKER")
	b.run(`echo AB""CD`)
	b.waitLine("ABCD")
}

func TestAttachResizesThePane(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, "api")) // 80x24
	a.waitPrompt()
	b := connect(t, r.path)
	attachedName(t, b.request(proto.TypeSessionAttach, proto.SessionAttach{Name: "api", Cols: 100, Rows: 30}))
	b.run("stty size")
	b.waitLine("30 100")
}

// Attaching moves the session to the new terminal: the one showing it before
// is told it was detached, and gets no more screens or say (brief 015,
// decision 2).
func TestAttachTakesTheSessionOver(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, "api"))
	a.waitPrompt()
	b := connect(t, r.path)
	attachedName(t, b.attachReq("api"))
	a.waitDetached("api")
	if l := b.list(); len(l) != 1 || l[0].Attached != 1 {
		t.Fatalf("sessions %+v, want api with one client", l)
	}
	a.run(`echo FROM""A`)
	b.run(`echo FROM""B`)
	b.waitLine("FROMB")
	// An observation window (CLAUDE.md §15): A's keys, sent before B's,
	// would have been echoed by now.
	time.Sleep(200 * time.Millisecond)
	if strings.Contains(b.text(), "FROMA") {
		t.Error("a detached client's keys reached the session")
	}
	a.mu.Lock()
	aScreen := testutil.ScreenText(a.screen)
	a.mu.Unlock()
	if strings.Contains(aScreen, "FROMB") {
		t.Error("a detached client still gets screens")
	}
}

// Without a name, attach picks the session used last: created, attached to
// or detached from most recently, as tmux does.
func TestAttachWithoutANamePicksTheLastUsed(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, "a"))
	attach(t, r.path, newReq(t, "b"))
	c := connect(t, r.path)
	steps := []struct {
		before func() // something that uses a session
		want   string
	}{
		{func() {}, "b"}, // created last
		{func() { a.detachNow("a") }, "a"},
		{func() { attachedName(t, c.attachReq("b")); c.detachNow("b") }, "b"},
	}
	for _, st := range steps {
		st.before()
		if got := attachedName(t, c.attachReq("")); got != st.want {
			t.Fatalf("attached to %q, want %q", got, st.want)
		}
		c.detachNow(st.want) // which uses it last again
	}
}

func TestAttachErrors(t *testing.T) {
	r := start(t)
	a := connect(t, r.path)
	cases := []struct {
		name    string
		payload any
		code    string
		msg     string
	}{
		{"no sessions yet", proto.SessionAttach{}, proto.CodeFailed, "no sessions"},
		{"an unknown name", proto.SessionAttach{Name: "nope"}, proto.CodeFailed, `no session named "nope"`},
		{"a bad payload", "not an object", proto.CodeBadRequest, "session.attach: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := a.request(proto.TypeSessionAttach, c.payload)
			if r.Error == nil || r.Error.Code != c.code || !strings.Contains(r.Error.Message, c.msg) {
				t.Fatalf("got %+v, want %s containing %q", r.Error, c.code, c.msg)
			}
		})
	}
}

// session.new with attach_existing is plain gomux: it attaches to the
// session if it exists and creates it otherwise, atomically (brief 015,
// decision 6).
func TestNewCanAttachToAnExistingSession(t *testing.T) {
	r := start(t)
	req := newReq(t, "main")
	req.AttachExisting = true
	a := attach(t, r.path, req)
	a.waitPrompt()
	a.run(`echo MAR""KER`)
	a.waitLine("MARKER")
	b := connect(t, r.path)
	if name := attachedName(t, b.request(proto.TypeSessionNew, req)); name != "main" {
		t.Fatalf("attached to %q, want main", name)
	}
	b.waitLine("MARKER")
	a.waitDetached("main")

	// Two at once give one session.
	req.Name = "both"
	errs := make(chan error, 2)
	for range 2 {
		c := connect(t, r.path)
		go func() { errs <- replyError(c.try(proto.TypeSessionNew, req)) }()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if got := names(b.list()); !slices.Equal(got, []string{"main", "both"}) {
		t.Fatalf("sessions %v, want [main both]", got)
	}
}

// Detaching leaves the session running and unattached.
func TestDetachKeepsTheSession(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, "api"))
	a.waitPrompt()
	a.detachNow("api")
	b := connect(t, r.path)
	if l := b.list(); len(l) != 1 || l[0].Attached != 0 {
		t.Fatalf("sessions %+v, want api unattached", l)
	}
	attachedName(t, b.attachReq("api"))
	b.run(`echo AB""CD`)
	b.waitLine("ABCD")
}

// gomux detach, run in a pane, detaches the terminal showing that pane's
// session.
func TestDetachByPane(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, "api"))
	a.waitPrompt()
	a.run(`echo "pane=$GOMUX_PANE"`)
	var pane int
	testutil.Eventually(t, 10*time.Second, "the pane's ID", func() bool {
		m := regexp.MustCompile(`(?m)^pane=(\d+)$`).FindStringSubmatch(a.text())
		if m != nil {
			pane, _ = strconv.Atoi(m[1])
		}
		return pane > 0
	})
	b := connect(t, r.path)
	if r := b.request(proto.TypeSessionDetach, proto.SessionDetach{Pane: pane}); r.Error != nil {
		t.Fatal(r.Error)
	}
	a.waitDetached("api")
	if r := b.request(proto.TypeSessionDetach, proto.SessionDetach{Pane: 999}); r.Error == nil || r.Error.Message != "no pane 999" {
		t.Fatalf("detaching an unknown pane: %+v", r.Error)
	}
}

// kill replies only once the session's programs are gone, like
// kill-server, and leaves other sessions alone.
func TestKillRepliesOnceTheProgramsAreGone(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, "a"))
	a.waitPrompt()
	a.run(`echo "pid=$$"`)
	pid := shellPID(t, a)
	b := attach(t, r.path, newReq(t, "b"))
	k := connect(t, r.path)
	if r := k.request(proto.TypeSessionKill, proto.SessionName{Name: "a"}); r.Error != nil {
		t.Fatal(r.Error)
	}
	if err := syscall.Kill(-pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("process group %d still exists after kill replied: %v", pid, err)
	}
	a.waitEvent(proto.TypeSessionClosed)
	if got := names(k.list()); !slices.Equal(got, []string{"b"}) {
		t.Fatalf("sessions %v, want [b]", got)
	}
	b.run(`echo AB""CD`)
	b.waitLine("ABCD")
	if r := k.request(proto.TypeSessionKill, proto.SessionName{Name: "a"}); r.Error == nil || r.Error.Message != `no session named "a"` {
		t.Fatalf("killing it again: %+v", r.Error)
	}
}

// A kill takes as long as the session's programs need, up to Term.Kill's
// grace period, but never holds the server meanwhile. Every kill of the
// session waiting at its end gets the reply, and nobody can attach to it.
func TestKillHoldsOnlyItsCaller(t *testing.T) {
	r := start(t)
	attach(t, r.path, newReq(t, "other")) // so the server outlives the kill
	a := attach(t, r.path, newReq(t, "stubborn"))
	a.waitPrompt()
	// Survives the hang-up, so Kill takes its 2 s grace, and says when it
	// came: the shell runs the trap between two sleeps.
	a.run(`trap 'echo GOT""HUP' HUP; echo LOO""PING; while :; do sleep 0.05; done`)
	a.waitLine("LOOPING")
	replies := make(chan error, 2)
	for range 2 {
		k := connect(t, r.path)
		go func() { replies <- replyError(k.try(proto.TypeSessionKill, proto.SessionName{Name: "stubborn"})) }()
	}
	a.waitLine("GOTHUP")
	c := connect(t, r.path)
	start := time.Now()
	if l := c.list(); len(l) != 2 {
		t.Fatalf("sessions %+v while the kill is under way, want both", l)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("session.list took %v while a kill was under way", d)
	}
	existing := newReq(t, "stubborn")
	existing.AttachExisting = true
	for _, r := range []proto.Message{c.attachReq("stubborn"), c.request(proto.TypeSessionNew, existing)} {
		if r.Error == nil || r.Error.Message != `session "stubborn" is being killed` {
			t.Errorf("attaching to the session being killed: %+v", r.Error)
		}
	}
	if name := attachedName(t, c.attachReq("")); name != "other" { // stubborn was used last, but is ending
		t.Errorf("attach without a name chose %q, want other", name)
	}
	for range 2 {
		if err := <-replies; err != nil {
			t.Fatal(err)
		}
	}
	if got := names(c.list()); !slices.Equal(got, []string{"other"}) {
		t.Fatalf("sessions %v, want [other]", got)
	}
}

// A kill waits for the pane's whole process group, not only its main
// program: here a job in the group ignores the hang-up that ends the shell,
// and lives until Term.Kill's SIGKILL.
func TestKillWaitsForTheWholeProcessGroup(t *testing.T) {
	r := start(t)
	shell := filepath.Join(t.TempDir(), "straggler")
	// Not interactive, so the job stays in the shell's process group.
	script := "#!/bin/sh\n" +
		"(trap '' HUP; echo STRAGGLING; while :; do sleep 0.05; done) &\n" +
		"echo \"pid=$$\"\n" +
		"while :; do sleep 0.05; done\n"
	if err := os.WriteFile(shell, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	req := newReq(t, "a")
	req.Env = shellEnv(t, "SHELL="+shell)
	a := attach(t, r.path, req)
	pid := shellPID(t, a)
	a.waitLine("STRAGGLING")
	attach(t, r.path, newReq(t, "b")) // so the server outlives the kill
	k := connect(t, r.path)
	if r := k.request(proto.TypeSessionKill, proto.SessionName{Name: "a"}); r.Error != nil {
		t.Fatal(r.Error)
	}
	// SIGKILLed processes leave the group a moment later, once reaped; the
	// straggler would stay for over a second if kill replied at the shell's
	// end.
	testutil.Eventually(t, 500*time.Millisecond, "the pane's process group to be gone", func() bool {
		return errors.Is(syscall.Kill(-pid, 0), syscall.ESRCH)
	})
}

func TestKillingTheLastSessionStopsTheServer(t *testing.T) {
	r := start(t)
	attach(t, r.path, newReq(t, "only"))
	k := connect(t, r.path)
	if r := k.request(proto.TypeSessionKill, proto.SessionName{Name: "only"}); r.Error != nil {
		t.Fatal(r.Error)
	}
	select {
	case err := <-r.done:
		if err != nil {
			t.Fatal(err)
		}
		r.done <- nil // for the cleanup's receive
	case <-time.After(10 * time.Second):
		t.Fatal("the server didn't stop after its last session was killed")
	}
	gone(t, r.path)
}

func TestRename(t *testing.T) {
	r := start(t)
	a := attach(t, r.path, newReq(t, "api"))
	attach(t, r.path, newReq(t, "db"))
	b := connect(t, r.path)
	cases := []struct {
		name, from, to, code, msg string
	}{
		{"an unknown session", "nope", "x", proto.CodeFailed, `no session named "nope"`},
		{"a name in use", "api", "db", proto.CodeFailed, `a session named "db" already exists`},
		{"an empty name", "api", "", proto.CodeBadRequest, "can't be empty"},
		{"a control character", "api", "a\x1b[2Jb", proto.CodeBadRequest, "control characters"},
		{"a name too long", "api", strings.Repeat("x", maxNameLen+1), proto.CodeBadRequest, "at most"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := b.request(proto.TypeSessionRename, proto.SessionRename{Name: c.from, To: c.to})
			if r.Error == nil || r.Error.Code != c.code || !strings.Contains(r.Error.Message, c.msg) {
				t.Fatalf("got %+v, want %s containing %q", r.Error, c.code, c.msg)
			}
		})
	}
	for _, to := range []string{"api", "web"} { // the same name is allowed and changes nothing
		if r := b.request(proto.TypeSessionRename, proto.SessionRename{Name: "api", To: to}); r.Error != nil {
			t.Fatalf("renaming api to %s: %v", to, r.Error)
		}
	}
	if got := names(b.list()); !slices.Equal(got, []string{"web", "db"}) {
		t.Fatalf("sessions %v, want [web db]", got)
	}
	// The terminal showing it learns the new name when it detaches.
	a.detachNow("web")
	if r := b.attachReq("api"); r.Error == nil {
		t.Fatal("the old name still attaches")
	}
	attachedName(t, b.attachReq("web"))
}
