package server

import (
	"io"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/R7rainz/gomux/internal/proto"
	"github.com/R7rainz/gomux/internal/term"
	"github.com/R7rainz/gomux/internal/testutil"
)

// connPair returns both ends of a Unix socket connection.
func connPair(t *testing.T) (server, client *net.UnixConn) {
	t.Helper()
	path := filepath.Join(testutil.SocketDir(t), "p.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	client, err = net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	server, err = ln.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close(); client.Close() })
	return server, client
}

// A message over the frame limit is never written, so the stream stays
// intact: the writer skips it and keeps the connection.
func TestOversizedMessageIsSkipped(t *testing.T) {
	sc, cc := connPair(t)
	cl := newClient(sc, slog.New(slog.NewTextHandler(io.Discard, nil)))
	go cl.writeLoop()
	huge := mustJSON(proto.Paste{Text: strings.Repeat("x", proto.MaxFrame)})
	cl.out <- outgoing{msg: proto.Message{Version: proto.Version, Type: "big", Payload: huge}}
	cl.out <- outgoing{msg: proto.Message{Version: proto.Version, Type: "small"}}
	close(cl.out)
	_ = cc.SetReadDeadline(time.Now().Add(5 * time.Second))
	m, err := proto.Read(cc)
	if err != nil || m.Type != "small" {
		t.Fatalf("got %+v, %v; want the small message", m, err)
	}
	<-cl.done
}

// A client that moves to another session while the previous session's screen
// still waits in its outbox must get the new session's screen too.
func TestSwitchingSessionsQueuesTheNewScreen(t *testing.T) {
	s := &server{clients: map[*client]struct{}{}}
	cl := newClient(nil, slog.New(slog.NewTextHandler(io.Discard, nil))) // no writer: everything stays queued
	s.clients[cl] = struct{}{}
	a := &session{pane: new(term.Pane), clients: map[*client]struct{}{}}
	b := &session{pane: new(term.Pane), clients: map[*client]struct{}{}}
	s.attach(cl, a)
	s.attach(cl, b)
	close(cl.out)
	var panes []*term.Pane
	for o := range cl.out {
		panes = append(panes, o.pane)
	}
	if !slices.Contains(panes, b.pane) {
		t.Fatal("no screen queued for the session the client switched to")
	}
	if _, ok := a.clients[cl]; ok {
		t.Fatal("still attached to the previous session")
	}
}
