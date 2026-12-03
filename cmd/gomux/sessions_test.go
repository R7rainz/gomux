package main

import (
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/R7rainz/gomux/internal/client"
	"github.com/R7rainz/gomux/internal/proto"
	"github.com/R7rainz/gomux/internal/term"
	"github.com/R7rainz/gomux/internal/testutil"
)

// Phase 3's exit criterion (CLAUDE.md §9): close the terminal, reattach, and
// the program is still running with its screen intact.
func TestSessionOutlivesItsTerminal(t *testing.T) {
	e := setupNew(t)
	first := e.outer(t, 80, 24, `"$GOMUX_BIN" new api; exec sleep 100`)
	ready(t, first, "ABCD")
	typeKeys(first, `i=0; while :; do i=$((i+1)); printf '\rcount %d ' $i; sleep 0.1; done`+"\r")
	waitFor(t, first, "count 3")
	first.Kill() // closing the window: the client gets a hang-up and dies

	testutil.Eventually(t, 10*time.Second, "ls to show api detached", func() bool {
		stdout, _, _ := e.gomux("ls")
		return strings.HasPrefix(stdout, "api ") && !strings.Contains(stdout, "(attached)")
	})

	second := e.outer(t, 80, 24, ttySettings+` > tty.before; "$GOMUX_BIN" attach api; echo "rc=$?"; `+
		ttySettings+` > tty.after; cmp -s tty.before tty.after && echo tty-restored; exec sleep 100`)
	waitFor(t, second, "ABCD") // the screen as the first terminal left it
	n := count(second)
	testutil.Eventually(t, 10*time.Second, "the counter to move on", func() bool { return count(second) > n })

	typeKeys(second, "`d")
	waitFor(t, second, "tty-restored") // raw mode undone
	s := screen(second)
	for _, want := range []string{"[detached (from session api)]", "rc=0"} {
		if !strings.Contains(s, want) {
			t.Errorf("after detaching, the terminal lacks %q", want)
		}
	}
	if stdout, _, _ := e.gomux("ls"); !strings.HasPrefix(stdout, "api ") || strings.Contains(stdout, "(attached)") {
		t.Errorf("after detaching, ls shows:\n%s", stdout)
	}
}

// count is the last number the counter in TestSessionOutlivesItsTerminal
// printed, or -1.
func count(p *term.Pane) int {
	m := regexp.MustCompile(`count (\d+)`).FindAllStringSubmatch(screen(p), -1)
	if m == nil {
		return -1
	}
	n, _ := strconv.Atoi(m[len(m)-1][1])
	return n
}

// Plain gomux creates the session "main", and reattaches it the next time.
// The first time detaches with `gomux detach` inside the pane.
func TestPlainGomuxReattachesMain(t *testing.T) {
	e := setupNew(t)
	p := e.outer(t, 80, 24, `"$GOMUX_BIN"; echo "rc1=$?"; read _; "$GOMUX_BIN"; echo "rc2=$?"; exec sleep 100`)
	ready(t, p, "ABCD")
	typeKeys(p, `"$GOMUX_BIN" detach`+"\r")
	waitFor(t, p, "rc1=0")
	if !strings.Contains(screen(p), "[detached (from session main)]") {
		t.Error("no detach message")
	}

	typeKeys(p, "\r") // on to the second gomux
	waitFor(t, p, "ABCD")
	ready(t, p, "EFGH")
	typeKeys(p, "`d")
	waitFor(t, p, "rc2=0")
	if stdout, _, _ := e.gomux("ls"); len(strings.Split(strings.TrimSpace(stdout), "\n")) != 1 || !strings.HasPrefix(stdout, "main ") {
		t.Errorf("ls shows:\n%s", stdout)
	}
}

// Attaching from a second terminal moves the session there.
func TestAttachFromASecondTerminalMovesTheSession(t *testing.T) {
	e := setupNew(t)
	first := e.outer(t, 80, 24, `"$GOMUX_BIN" new api; echo "rc=$?"; exec sleep 100`)
	ready(t, first, "ABCD")
	second := e.outer(t, 100, 30, `"$GOMUX_BIN" attach; exec sleep 100`) // no name: the session used last
	waitFor(t, second, "ABCD")
	waitFor(t, first, "rc=0")
	if !strings.Contains(screen(first), "[detached (from session api)]") {
		t.Error("the first terminal doesn't say why it detached")
	}
	typeKeys(second, "stty size\r")
	waitFor(t, second, "30 100") // the pane took the second terminal's size
}

func TestKillAndRename(t *testing.T) {
	e := setup(t)
	srv := e.cmd("server", "--foreground")
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	testutil.Eventually(t, 10*time.Second, "the server's socket", e.socketExists)
	for _, name := range []string{"api", "notes"} {
		conn, err := client.Dial(e.path, "vtest")
		if err != nil {
			t.Fatal(err)
		}
		req := proto.SessionNew{Name: name, Dir: t.TempDir(), Cols: 80, Rows: 24, Env: []string{"SHELL=/bin/sh", "HOME=" + t.TempDir()}}
		if _, err := conn.Request(proto.TypeSessionNew, req); err != nil {
			t.Fatal(err)
		}
		conn.Close() // the session lives on, detached
	}

	steps := []struct {
		args   []string
		code   int
		stderr string
		ls     string // the session names after it
	}{
		{[]string{"rename", "api", "web"}, 0, "", "web notes"},
		{[]string{"rename", "web", "notes"}, 1, `a session named "notes" already exists`, "web notes"},
		{[]string{"rename", "nope", "x"}, 1, `no session named "nope"`, "web notes"},
		{[]string{"rename", "web"}, 1, "usage: gomux rename <old> <new>", "web notes"},
		{[]string{"kill", "nope"}, 1, `no session named "nope"`, "web notes"},
		{[]string{"kill"}, 1, "usage: gomux kill <name>", "web notes"},
		{[]string{"kill", "web"}, 0, "", "notes"},
	}
	for _, st := range steps {
		_, stderr, code := e.gomux(st.args...)
		if code != st.code || !strings.Contains(stderr, st.stderr) {
			t.Errorf("gomux %s: code %d, stderr %q; want %d, %q", strings.Join(st.args, " "), code, stderr, st.code, st.stderr)
		}
		if got := names(t, e); got != st.ls {
			t.Errorf("after gomux %s, ls shows %q, want %q", strings.Join(st.args, " "), got, st.ls)
		}
	}

	// Killing the last session stops the server, once it has answered.
	if _, stderr, code := e.gomux("kill", "notes"); code != 0 {
		t.Fatalf("kill notes: code %d, stderr %q", code, stderr)
	}
	if err := waitExit(t, srv); err != nil {
		t.Fatalf("server exit: %v", err)
	}
}

// names lists the sessions ls shows, by name.
func names(t *testing.T, e *env) string {
	t.Helper()
	stdout, stderr, code := e.gomux("ls")
	if code != 0 {
		t.Fatalf("ls: code %d, stderr %q", code, stderr)
	}
	var names []string
	for _, line := range strings.Split(strings.TrimSpace(stdout), "\n") {
		names = append(names, strings.Fields(line)[0])
	}
	return strings.Join(names, " ")
}

// Commands that need a running server don't start one, and detach needs a pane.
func TestCommandsWithoutAServer(t *testing.T) {
	e := setupNew(t)
	for _, args := range [][]string{{"kill", "api"}, {"rename", "api", "web"}} {
		if _, stderr, code := e.gomux(args...); code != 1 || !strings.Contains(stderr, "no server running on "+e.path) {
			t.Errorf("gomux %s: code %d, stderr %q", strings.Join(args, " "), code, stderr)
		}
	}

	detach := []struct {
		env  []string
		want string
	}{
		{nil, "detach works inside a gomux pane"},
		{[]string{"GOMUX=" + e.path, "GOMUX_PANE=x"}, `GOMUX_PANE is "x", not a pane ID`},
		{[]string{"GOMUX=" + e.path, "GOMUX_PANE=1"}, "no server running on " + e.path},
	}
	for _, d := range detach {
		c := exec.Command(e.bin, "detach")
		c.Env = append(withoutKey(withoutKey(os.Environ(), "GOMUX"), "GOMUX_PANE"), d.env...)
		if out, err := c.CombinedOutput(); err == nil || !strings.Contains(string(out), d.want) {
			t.Errorf("detach with %q: %v, %q; want %q", d.env, err, out, d.want)
		}
	}

	p := e.outer(t, 80, 24, `"$GOMUX_BIN" attach; echo "rc=$?"; exec sleep 100`)
	waitFor(t, p, "rc=1")
	if !strings.Contains(screen(p), "no server running") {
		t.Error("attach doesn't say there is no server")
	}
	if e.socketExists() {
		t.Error("attach started a server")
	}
}
