package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/R7rainz/gomux/internal/proto"
	"github.com/R7rainz/gomux/internal/term"
	"github.com/R7rainz/gomux/internal/testutil"
)

// setupNew is setup for tests that run `gomux new`. It stops the server
// they start, and fails the test if any gomux process, the autostarted
// server included (its stderr is /dev/null), reported a data race.
func setupNew(t *testing.T) *env {
	e := setup(t)
	t.Cleanup(func() {
		_, _, _ = e.gomux("kill-server")
		reports, _ := filepath.Glob(filepath.Join(e.dir, "race.*"))
		for _, r := range reports {
			b, _ := os.ReadFile(r)
			t.Errorf("data race reported in %s:\n%s", r, b)
		}
	})
	return e
}

// outerEnv is the environment of the stand-in terminal: the test's own,
// without anything gomux-related, plus a private HOME and state directory,
// /bin/sh as the shell, and the test's gomux as $GOMUX_BIN. changes are
// KEY=value pairs to set, or bare KEYs to remove.
func (e *env) outerEnv(changes ...string) []string {
	base := []string{
		"GOMUX", "GOMUX_PANE", "GOMUX_SOCKET=" + e.path, "GOMUX_BIN=" + e.bin,
		"SHELL=/bin/sh", "HOME=" + filepath.Join(e.dir, "home"), "ENV",
		"XDG_STATE_HOME=" + filepath.Join(e.dir, "state"), "XDG_RUNTIME_DIR",
		"TERM=xterm-256color", "GORACE=log_path=" + filepath.Join(e.dir, "race"),
	}
	env := os.Environ()
	for _, kv := range append(base, changes...) {
		k, _, set := strings.Cut(kv, "=")
		env = withoutKey(env, k)
		if set {
			env = append(env, kv)
		}
	}
	return env
}

// outer runs script with /bin/sh in a pane of its own, standing in for the
// user's terminal: `gomux new` draws into its emulator, and the test types
// into it as a user would.
func (e *env) outer(t *testing.T, cols, rows int, script string, changes ...string) *term.Pane {
	t.Helper()
	home := filepath.Join(e.dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	// The login shell in the session reads it after /etc/profile, which on
	// macOS sets a prompt of its own.
	if err := os.WriteFile(filepath.Join(home, ".profile"), []byte("PS1='"+prompt+" '\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := term.StartPane(term.Spec{
		Path: "/bin/sh", Args: []string{"sh", "-c", script}, Dir: e.dir,
		Env: e.outerEnv(changes...), Cols: cols, Rows: rows,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			t.Logf("the terminal showed:\n%s", screen(p))
		}
		p.Kill()
	})
	return p
}

func screen(p *term.Pane) string { return testutil.ScreenText(p.Snapshot()) }

func waitFor(t *testing.T, p *term.Pane, want string) {
	t.Helper()
	testutil.Eventually(t, 15*time.Second, "the terminal to show "+want, func() bool {
		return strings.Contains(screen(p), want)
	})
}

// typeKeys types s into the stand-in terminal, \r being Enter.
func typeKeys(p *term.Pane, s string) {
	for _, r := range s {
		k := proto.Key{Code: r, Text: string(r)}
		if r == '\r' {
			k = proto.Key{Code: '\r'}
		}
		p.SendKey(k)
	}
}

// prompt is the prompt of the shell inside test sessions (see outer).
const prompt = "gomux-test$"

// ready waits until the shell inside the session waits at a fresh prompt, as
// a user would before typing, and then for it to answer.
func ready(t *testing.T, p *term.Pane, marker string) {
	t.Helper()
	testutil.Eventually(t, 15*time.Second, "the shell's prompt", func() bool {
		lines := strings.Split(strings.TrimRight(screen(p), "\n"), "\n")
		return strings.HasSuffix(lines[len(lines)-1], prompt) // a snapshot drops the trailing space
	})
	typeKeys(p, "echo "+marker[:2]+`""`+marker[2:]+"\r") // the output, not the typed line, has it whole
	waitFor(t, p, marker)
}

// ttySettings prints the outer terminal's settings, to compare before and
// after gomux. The kernel sets pendin whenever a terminal goes back to line
// mode, and clears it on the next read; the scripts don't read, so it's
// ignored.
const ttySettings = `stty -a | tr ' ;' '\n\n' | grep -v pendin`

func TestNewShowsTheShellAndGivesTheTerminalBack(t *testing.T) {
	e := setupNew(t)
	p := e.outer(t, 80, 24, ttySettings+` > tty.before; echo before-gomux; "$GOMUX_BIN" new; echo "rc=$?"; `+
		ttySettings+` > tty.after; cmp -s tty.before tty.after && echo tty-restored; exec sleep 100`)

	ready(t, p, "ABCD") // autostarted the server, created the session, drew it, typed into it
	if !e.socketExists() {
		t.Fatal("no server socket")
	}
	if err := p.Resize(100, 30); err != nil {
		t.Fatal(err)
	}
	typeKeys(p, "stty size\r")
	waitFor(t, p, "30 100")
	if err := p.Resize(80, 24); err != nil { // as before gomux, for the settings check
		t.Fatal(err)
	}

	typeKeys(p, "exit\r")
	waitFor(t, p, "tty-restored") // raw mode undone
	s := screen(p)
	for _, want := range []string{"before-gomux", "[exited]", "rc=0"} { // the main screen is back
		if !strings.Contains(s, want) {
			t.Errorf("after exit, the terminal lacks %q", want)
		}
	}
	if p.Snapshot().Cursor.Hidden {
		t.Error("the cursor is still hidden")
	}
	testutil.Eventually(t, 10*time.Second, "the server to stop with its last session", func() bool { return !e.socketExists() })
}

func TestNewEndsWhenTheServerIsKilled(t *testing.T) {
	e := setupNew(t)
	p := e.outer(t, 80, 24, `"$GOMUX_BIN" new; echo "rc=$?"; exec sleep 100`)
	ready(t, p, "ABCD")
	if _, stderr, code := e.gomux("kill-server"); code != 0 {
		t.Fatalf("kill-server: %d %s", code, stderr)
	}
	waitFor(t, p, "rc=1")
	if !strings.Contains(screen(p), "[server exited]") {
		t.Error("no [server exited]")
	}
}

// Two `gomux new` with no server running end up with one server.
func TestConcurrentNewStartsOneServer(t *testing.T) {
	e := setupNew(t)
	a := e.outer(t, 80, 24, `"$GOMUX_BIN" new; exec sleep 100`)
	b := e.outer(t, 80, 24, `"$GOMUX_BIN" new; exec sleep 100`)
	ready(t, a, "AAAA")
	ready(t, b, "BBBB")
	stdout, stderr, code := e.gomux("ls")
	if code != 0 || strings.Count(stdout, "(attached)") != 2 {
		t.Fatalf("ls: code %d\n%s%s", code, stdout, stderr)
	}
}

func TestNewReportsAServerThatCantStart(t *testing.T) {
	e := setupNew(t)
	run := filepath.Join(e.dir, "run")
	if err := os.MkdirAll(filepath.Join(run, "gomux"), 0o755); err != nil { // not private: the server refuses
		t.Fatal(err)
	}
	p := e.outer(t, 250, 10, `"$GOMUX_BIN" new; echo "rc=$?"; exec sleep 100`, "GOMUX_SOCKET", "XDG_RUNTIME_DIR="+run)
	waitFor(t, p, "rc=1")
	s := screen(p)
	if !strings.Contains(s, "exited at start-up") || !strings.Contains(s, filepath.Join("state", "gomux", "server.log")) {
		t.Fatal("the error doesn't say the server failed, or where its log is")
	}
}

// new, attach and plain gomux refuse to show a session inside a pane of the
// same server, unless forced.
func TestRefusesToNestInTheSameServer(t *testing.T) {
	e := setup(t)
	run := func(gomuxVar string, args ...string) string {
		c := exec.Command(e.bin, args...)
		c.Env = append(withoutKey(os.Environ(), "GOMUX"), "GOMUX_SOCKET="+e.path, "GOMUX="+gomuxVar)
		out, _ := c.CombinedOutput() // stdin and stdout aren't terminals
		return string(out)
	}
	for _, cmd := range [][]string{{"new"}, {"attach", "api"}, {}} {
		out := run(e.path, cmd...)
		if !strings.Contains(out, "nested with care") {
			t.Errorf("gomux %v inside a pane of the same server: %q", cmd, out)
		}
		if len(cmd) == 0 && !strings.Contains(out, "use gomux attach --force main") { // plain gomux has no flags
			t.Errorf("plain gomux doesn't say how to get past the guard: %q", out)
		}
		past := []string{run("/another/server.sock", cmd...)}
		if len(cmd) > 0 { // plain gomux has no flags
			past = append(past, run(e.path, append(cmd, "--force")...))
		}
		for _, out := range past {
			if !strings.Contains(out, "needs a terminal") {
				t.Errorf("gomux %v past the guard should only lack a terminal: %q", cmd, out)
			}
		}
	}
}

// Real full-screen programs work in a session (CLAUDE.md §9, Phase 2's exit).
// Skipped where they aren't installed, as on CI.
func TestAppsRunInsideNew(t *testing.T) {
	if testing.Short() {
		t.Skip("slow")
	}
	apps := []struct{ name, shows, quit string }{
		{"nvim", "NVIM", ":q\r"},
		{"btop", "cpu", "q"},
	}
	for _, app := range apps {
		t.Run(app.name, func(t *testing.T) {
			if _, err := exec.LookPath(app.name); err != nil {
				t.Skip(app.name + " isn't installed")
			}
			e := setupNew(t)
			p := e.outer(t, 120, 40, `"$GOMUX_BIN" new; exec sleep 100`)
			ready(t, p, "ABCD")
			typeKeys(p, app.name+"\r")
			waitFor(t, p, app.shows)
			typeKeys(p, app.quit)
			ready(t, p, "EFGH") // back at a fresh prompt: keys typed sooner would reach the quitting app
		})
	}
}
