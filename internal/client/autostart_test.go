package client

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/R7rainz/gomux/internal/proto"
	"github.com/R7rainz/gomux/internal/sock"
	"github.com/R7rainz/gomux/internal/testutil"
)

// TestMain lets the test binary double as the server DialOrStart starts
// (exe "server"), with the behavior GOMUX_TEST_FAKE_SERVER names.
func TestMain(m *testing.M) {
	if mode := os.Getenv("GOMUX_TEST_FAKE_SERVER"); mode != "" && len(os.Args) > 1 && os.Args[1] == "server" {
		fakeServerProcess(mode, os.Getenv("GOMUX_SOCKET"))
		return
	}
	os.Exit(m.Run())
}

// fakeServerProcess is a server that, with mode "listen", answers one hello with
// its session ID, process ID and working directory as its version, then
// exits when that connection closes. With "fail" it exits at once, and with
// "hang" it never listens.
func fakeServerProcess(mode, path string) {
	switch mode {
	case "fail":
		os.Exit(1)
	case "hang":
		time.Sleep(5 * time.Second)
		os.Exit(1)
	}
	ln, err := sock.Listen(path, false)
	if err != nil {
		os.Exit(3)
	}
	defer ln.Close()
	c, err := ln.AcceptUnix()
	if err != nil {
		os.Exit(4)
	}
	m, err := proto.Read(c)
	if err != nil {
		os.Exit(5)
	}
	sid, _ := unix.Getsid(0)
	wd, _ := os.Getwd()
	payload, _ := json.Marshal(proto.HelloReply{ServerVersion: fmt.Sprintf("sid=%d pid=%d wd=%s", sid, os.Getpid(), wd)})
	_ = proto.Write(c, proto.Message{Version: proto.Version, Type: proto.TypeHello, RequestID: m.RequestID, Payload: payload})
	_, _ = proto.Read(c) // until the client hangs up
}

func socketFor(t *testing.T, mode string) string {
	path := filepath.Join(testutil.SocketDir(t), "s.sock")
	t.Setenv("GOMUX_SOCKET", path)
	t.Setenv("GOMUX_TEST_FAKE_SERVER", mode)
	return path
}

// The server it starts must leave this terminal's session, so closing the
// terminal doesn't hang it up, and keep no directory busy.
func TestDialOrStartStartsADetachedServer(t *testing.T) {
	path := socketFor(t, "listen")
	c, err := DialOrStart(path, "test", os.Args[0], "LOG")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var sid, pid int
	var wd string
	if _, err := fmt.Sscanf(c.ServerVersion, "sid=%d pid=%d wd=%s", &sid, &pid, &wd); err != nil {
		t.Fatalf("server reported %q: %v", c.ServerVersion, err)
	}
	if sid != pid {
		t.Errorf("the server is in session %d, not its own (%d)", sid, pid)
	}
	if mine, _ := unix.Getsid(0); sid == mine {
		t.Error("the server shares this process's session")
	}
	if wd != "/" {
		t.Errorf("the server runs in %s, want /", wd)
	}
}

func TestDialOrStartUsesARunningServer(t *testing.T) {
	path := fakeServer(t, func(c *net.UnixConn) {
		reply(c, `{"server_version":"running"}`, nil)
		_, _ = proto.Read(c)
	})
	c, err := DialOrStart(path, "test", "/nonexistent/gomux", "LOG") // starting anything would fail
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.ServerVersion != "running" {
		t.Fatalf("connected to %q", c.ServerVersion)
	}
}

// A server that dies at start-up is reported at once, with the log to read.
func TestDialOrStartReportsAServerThatExits(t *testing.T) {
	path := socketFor(t, "fail")
	start := time.Now()
	_, err := DialOrStart(path, "test", os.Args[0], "LOG")
	if err == nil || !strings.Contains(err.Error(), "exited at start-up") || !strings.Contains(err.Error(), "see LOG") {
		t.Fatalf("got %v", err)
	}
	if d := time.Since(start); d > startTimeout/2 {
		t.Fatalf("took %v: it waited for the timeout instead of noticing the exit", d)
	}
}

func TestDialOrStartGivesUpOnAServerThatNeverListens(t *testing.T) {
	defer func(d time.Duration) { startTimeout = d }(startTimeout)
	startTimeout = 200 * time.Millisecond
	path := socketFor(t, "hang")
	_, err := DialOrStart(path, "test", os.Args[0], "LOG")
	if err == nil || !strings.Contains(err.Error(), "didn't start within") || !strings.Contains(err.Error(), "see LOG") {
		t.Fatalf("got %v", err)
	}
}

// The server runs in /, so a relative GOMUX_SOCKET must reach it absolute.
func TestDialOrStartWithARelativeSocketPath(t *testing.T) {
	path := socketFor(t, "listen")
	t.Chdir(filepath.Dir(path))
	t.Setenv("GOMUX_SOCKET", filepath.Base(path)) // as the user set it; path is what config resolves it to
	c, err := DialOrStart(path, "test", os.Args[0], "LOG")
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}
