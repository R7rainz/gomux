package sock

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/R7rainz/gomux/internal/testutil"
)

func TestPrivateDir(t *testing.T) {
	base := testutil.SocketDir(t)
	uid := os.Getuid()

	fresh := filepath.Join(base, "fresh")
	if err := ensurePrivateDir(fresh, uid); err != nil {
		t.Fatalf("creating: %v", err)
	}
	if fi, err := os.Stat(fresh); err != nil {
		t.Fatal(err)
	} else if fi.Mode().Perm() != 0o700 {
		t.Fatalf("created with %#o, want 0700", fi.Mode().Perm())
	}
	if err := ensurePrivateDir(fresh, uid); err != nil {
		t.Fatalf("existing private dir refused: %v", err)
	}

	open := filepath.Join(base, "open")
	if err := os.Mkdir(open, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(open, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(fresh, link); err != nil {
		t.Fatal(err)
	}

	refused := []struct {
		name, dir string
		uid       int
		mention   string
	}{
		{"group/other access", open, uid, "chmod 700"},
		{"symlink", link, uid, "not a directory"},
		{"another owner", fresh, uid + 1, "another user"},
	}
	for _, r := range refused {
		if err := ensurePrivateDir(r.dir, r.uid); err == nil || !strings.Contains(err.Error(), r.mention) {
			t.Errorf("%s: got %v, want an error mentioning %q", r.name, err, r.mention)
		}
	}
}

func TestListenSocketMode(t *testing.T) {
	path := filepath.Join(testutil.SocketDir(t), "gomux", "s.sock")
	ln, err := Listen(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if fi.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %#o, want 0600", fi.Mode().Perm())
	}
	ln.Close()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket not removed on close: %v", err)
	}
}

func TestListenWhatsAlreadyThere(t *testing.T) {
	dir := testutil.SocketDir(t)

	// A live server: refuse.
	live := filepath.Join(dir, "live.sock")
	ln, err := Listen(live, false)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	if _, err := Listen(live, false); !errors.Is(err, ErrRunning) {
		t.Fatalf("second server: got %v, want ErrRunning", err)
	}

	// A stale socket (bound, listener gone, file left behind): removed.
	stale := filepath.Join(dir, "stale.sock")
	sl, err := net.ListenUnix("unix", &net.UnixAddr{Name: stale, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	sl.SetUnlinkOnClose(false)
	sl.Close()
	ln2, err := Listen(stale, false)
	if err != nil {
		t.Fatalf("stale socket not cleared: %v", err)
	}
	ln2.Close()

	// A regular file: refused, and left alone.
	file := filepath.Join(dir, "file.sock")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(file, false); err == nil || !strings.Contains(err.Error(), "not a socket") {
		t.Fatalf("regular file: got %v", err)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatalf("regular file was removed: %v", err)
	}
}

func TestDialAndPeer(t *testing.T) {
	path := filepath.Join(testutil.SocketDir(t), "s.sock")
	if _, err := Dial(path); !errors.Is(err, ErrNoServer) {
		t.Fatalf("no server: got %v, want ErrNoServer", err)
	}

	ln, err := Listen(path, false)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan *net.UnixConn, 1)
	go func() {
		c, err := ln.AcceptUnix()
		if err == nil {
			accepted <- c
		}
	}()

	c, err := Dial(path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	uid, pid, err := Peer(c) // the client's view of the server: this test process
	if err != nil || uid != uint32(os.Getuid()) || pid != os.Getpid() {
		t.Fatalf("client sees uid=%d pid=%d err=%v; want uid=%d pid=%d", uid, pid, err, os.Getuid(), os.Getpid())
	}
	sc := <-accepted
	defer sc.Close()
	if uid, pid, err := Peer(sc); err != nil || uid != uint32(os.Getuid()) || pid != os.Getpid() {
		t.Fatalf("server sees uid=%d pid=%d err=%v", uid, pid, err)
	}
}

// A server between bind and listen refuses connections, just like a stale
// socket. Holding the start-up lock across that window is what keeps a
// second server from deleting the first one's socket and orphaning it.
func TestListenWaitsForAServerStartingUp(t *testing.T) {
	path := filepath.Join(testutil.SocketDir(t), "s.sock")
	unlock, err := lock(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	fd, err := syscall.Socket(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fd)
	if err := syscall.Bind(fd, &syscall.SockaddrUnix{Name: path}); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)

	result := make(chan error, 1)
	go func() {
		ln, err := Listen(path, false)
		if err == nil {
			ln.Close()
		}
		result <- err
	}()
	// Observation window: Listen must neither return nor touch the socket
	// while the starting server holds the lock.
	select {
	case err := <-result:
		t.Fatalf("Listen returned %v while another server was starting", err)
	case <-time.After(200 * time.Millisecond):
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the starting server's socket is gone: %v", err)
	}

	if err := syscall.Listen(fd, 1); err != nil {
		t.Fatal(err)
	}
	unlock()
	if err := <-result; !errors.Is(err, ErrRunning) {
		t.Fatalf("got %v, want ErrRunning", err)
	}
}

// Many servers starting at once: exactly one wins, and its socket answers.
func TestConcurrentListenHasOneWinner(t *testing.T) {
	path := filepath.Join(testutil.SocketDir(t), "s.sock")
	const n = 20
	type result struct {
		ln  *net.UnixListener
		err error
	}
	results := make(chan result, n)
	start := make(chan struct{})
	for range n {
		go func() {
			<-start
			ln, err := Listen(path, false)
			results <- result{ln, err}
		}()
	}
	close(start)
	var winners []*net.UnixListener
	for range n {
		r := <-results
		switch {
		case r.err == nil:
			winners = append(winners, r.ln)
		case !errors.Is(r.err, ErrRunning):
			t.Errorf("a losing server got %v, want ErrRunning", r.err)
		}
	}
	defer func() {
		for _, ln := range winners {
			ln.Close()
		}
	}()
	if len(winners) != 1 {
		t.Fatalf("%d servers listen, want 1", len(winners))
	}
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatalf("the winner's socket doesn't answer: %v", err)
	}
	c.Close()
}

// A lock held too long (in a GOMUX_SOCKET directory others can write to,
// another user can hold it forever) must make start-up fail, not hang.
func TestLockGivesUpOnAHeldLock(t *testing.T) {
	defer func(d time.Duration) { lockWait = d }(lockWait)
	lockWait = 100 * time.Millisecond
	path := filepath.Join(testutil.SocketDir(t), "s.sock.lock")
	unlock, err := lock(path)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	result := make(chan error, 1)
	go func() {
		u, err := lock(path)
		if err == nil {
			u()
		}
		result <- err
	}()
	select {
	case err := <-result:
		if err == nil || !strings.Contains(err.Error(), "held") {
			t.Fatalf("got %v, want an error that the lock is held", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("lock waited forever for a held lock")
	}
}
