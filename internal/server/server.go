// Package server is the gomux server: it owns all runtime state and serves
// clients over the Unix socket (CLAUDE.md §6.1–§6.3).
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"github.com/R7rainz/gomux/internal/proto"
	"github.com/R7rainz/gomux/internal/sock"
)

// handshakeTimeout bounds how long a new connection may take to send hello.
var handshakeTimeout = 5 * time.Second

// shutdownFlush is how long each connection gets at shutdown to send what is
// still queued for it.
const shutdownFlush = time.Second

type server struct {
	version string
	ln      *net.UnixListener
	socket  string // the socket's path, for panes' GOMUX variable
	log     *slog.Logger
	ctx     context.Context    // the server's lifetime
	stop    context.CancelFunc // starts the shutdown

	// To the event loop.
	connected chan *client
	msgs      chan clientMsg
	gone      chan *client
	changed   chan *session
	exited    chan *session
	killed    chan *session // a session.kill's Term.Kill has returned

	forwarders sync.WaitGroup // one per session (see forward)
	kills      sync.WaitGroup // one per session.kill in progress (see kill)

	// Owned by the event loop.
	clients    map[*client]struct{}
	sessions   []*session // in creation order
	lastPaneID int
	uses       int // counts attaches and detaches, to find the session used last
	dying      int // sessions whose Term.Kill hasn't returned yet
}

type clientMsg struct {
	cl *client
	m  proto.Message
}

// Serve serves clients on ln until ctx is canceled, a client sends
// server.kill, or the last session ends. It then closes the listener (which
// removes the socket file), kills every pane, gives each connection
// shutdownFlush to send what is queued for it, and returns once every
// goroutine has finished.
func Serve(ctx context.Context, ln *net.UnixListener, version string, log *slog.Logger) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	s := &server{
		version:   version,
		ln:        ln,
		socket:    ln.Addr().String(),
		log:       log,
		ctx:       ctx,
		stop:      stop,
		connected: make(chan *client),
		msgs:      make(chan clientMsg),
		gone:      make(chan *client),
		changed:   make(chan *session),
		exited:    make(chan *session),
		killed:    make(chan *session),
		clients:   map[*client]struct{}{},
	}
	loopDone := make(chan struct{})
	go func() { s.loop(ctx); close(loopDone) }() // closes ln as it stops, which ends the accept loop

	var (
		mu    sync.Mutex
		conns = map[*net.UnixConn]struct{}{}
		wg    sync.WaitGroup
	)
	for {
		c, err := ln.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				break
			}
			log.Error("accept failed", "err", err)
			time.Sleep(100 * time.Millisecond) // e.g. out of file descriptors: don't spin
			continue
		}
		mu.Lock()
		conns[c] = struct{}{}
		mu.Unlock()
		wg.Go(func() {
			s.serveConn(ctx, c)
			if ctx.Err() != nil {
				<-loopDone // close only after the socket and the panes are gone (see shutdown)
			}
			c.Close()
			mu.Lock()
			delete(conns, c)
			mu.Unlock()
		})
	}
	// The deadline bounds clients that don't read what is left for them, and
	// connections still in their handshake.
	<-loopDone
	mu.Lock()
	for c := range conns {
		_ = c.SetDeadline(time.Now().Add(shutdownFlush))
	}
	mu.Unlock()
	wg.Wait()
	log.Info("server stopped")
	return nil
}

// loop is the event loop: the only goroutine that touches server state
// (CLAUDE.md §6.3). It never blocks on a client or a pane's program.
func (s *server) loop(ctx context.Context) {
	defer s.shutdown()
	for {
		select {
		case <-ctx.Done():
			return
		case cl := <-s.connected:
			s.clients[cl] = struct{}{}
		case cm := <-s.msgs:
			s.handle(cm.cl, cm.m)
		case cl := <-s.gone:
			s.drop(cl)
		case se := <-s.changed:
			for cl := range se.clients {
				s.queueScreen(cl, se)
			}
		case se := <-s.exited:
			s.end(se)
		case se := <-s.killed:
			s.killDone(se)
		}
	}
}

// shutdown closes the listener, which removes the socket file, kills every
// pane in parallel, and then closes every outbox, so each writer sends what is
// left and closes its connection. A client that sees its connection close
// therefore knows the socket and the panes are gone.
func (s *server) shutdown() {
	s.ln.Close()
	var wg sync.WaitGroup
	for _, se := range s.sessions {
		wg.Go(se.pane.Kill)
	}
	wg.Wait()
	s.forwarders.Wait()
	s.kills.Wait()
	for cl := range s.clients {
		close(cl.out)
	}
}

func (s *server) handle(cl *client, m proto.Message) {
	if _, ok := s.clients[cl]; !ok {
		return // dropped while this message was on its way
	}
	if m.RequestID == "" {
		s.event(cl, m)
		return
	}
	reply := proto.Message{Version: proto.Version, Type: m.Type, RequestID: m.RequestID}
	switch m.Type {
	case proto.TypeSessionList:
		reply.Payload = mustJSON(s.list())
	case proto.TypeSessionNew:
		var req proto.SessionNew
		if err := json.Unmarshal(m.Payload, &req); err != nil {
			reply.Error = badRequest(m.Type, err)
			break
		}
		if req.AttachExisting && req.Name != "" && s.find(req.Name) != nil {
			se, perr := s.target(req.Name)
			if perr != nil {
				reply.Error = perr
				break
			}
			s.attachTo(cl, se, req.Cols, req.Rows, reply)
			return
		}
		se, perr := s.newSession(req)
		if perr != nil {
			reply.Error = perr
			break
		}
		s.attachTo(cl, se, req.Cols, req.Rows, reply)
		return
	case proto.TypeSessionAttach:
		var req proto.SessionAttach
		if err := json.Unmarshal(m.Payload, &req); err != nil {
			reply.Error = badRequest(m.Type, err)
			break
		}
		se, perr := s.target(req.Name)
		if perr != nil {
			reply.Error = perr
			break
		}
		s.attachTo(cl, se, req.Cols, req.Rows, reply)
		return
	case proto.TypeSessionKill:
		var req proto.SessionName
		if err := json.Unmarshal(m.Payload, &req); err != nil {
			reply.Error = badRequest(m.Type, err)
			break
		}
		se, perr := s.named(req.Name)
		if perr != nil {
			reply.Error = perr
			break
		}
		s.kill(se, waiter{cl, reply}) // replies once the session's programs are gone
		return
	case proto.TypeSessionRename:
		var req proto.SessionRename
		if err := json.Unmarshal(m.Payload, &req); err != nil {
			reply.Error = badRequest(m.Type, err)
			break
		}
		reply.Error = s.rename(req.Name, req.To)
	case proto.TypeSessionDetach:
		var req proto.SessionDetach
		if err := json.Unmarshal(m.Payload, &req); err != nil {
			reply.Error = badRequest(m.Type, err)
			break
		}
		se := s.withPane(req.Pane)
		if se == nil {
			reply.Error = &proto.Error{Code: proto.CodeFailed, Message: fmt.Sprintf("no pane %d", req.Pane)}
			break
		}
		for c := range se.clients {
			s.detachClient(c)
		}
	case proto.TypeServerKill:
		s.send(cl, outgoing{msg: reply}) // sent before the connection closes
		s.log.Info("shutting down at a client's request")
		s.stop()
		return
	default:
		reply.Error = &proto.Error{Code: proto.CodeUnknownType, Message: fmt.Sprintf("unknown request type %q", m.Type)}
	}
	s.send(cl, outgoing{msg: reply})
}

// event handles a message without a request ID: input for the client's
// session. Events that can't be used are ignored; they get no reply.
func (s *server) event(cl *client, m proto.Message) {
	se := cl.session
	if se == nil {
		cl.log.Debug("ignoring an event from a client that isn't attached", "type", m.Type)
		return
	}
	var err error
	switch m.Type {
	case proto.TypeInputKey:
		var k proto.Key
		if err = json.Unmarshal(m.Payload, &k); err == nil {
			se.pane.SendKey(k)
		}
	case proto.TypeInputPaste:
		var p proto.Paste
		if err = json.Unmarshal(m.Payload, &p); err == nil {
			err = se.pane.Paste(p.Text) // refused whole while the program isn't reading its input
		}
	case proto.TypeClientResize:
		var sz proto.Size
		if err = json.Unmarshal(m.Payload, &sz); err == nil {
			err = se.pane.Resize(clampSize(sz.Cols, sz.Rows))
		}
	case proto.TypeClientDetach:
		s.detachClient(cl)
	default:
		err = errors.New("unknown event")
	}
	if err != nil {
		cl.log.Debug("ignoring an event", "type", m.Type, "err", err) // never the payload: it may hold keystrokes
	}
}

func (s *server) serveConn(ctx context.Context, c *net.UnixConn) {
	uid, pid, err := sock.Peer(c)
	if err != nil || uid != uint32(os.Getuid()) {
		s.log.Warn("rejected a connection from another user", "uid", uid, "pid", pid, "err", err)
		return
	}
	log := s.log.With("client_pid", pid)
	if !s.handshake(c, log) {
		return
	}
	cl := newClient(c, log)
	select {
	case s.connected <- cl:
	case <-ctx.Done():
		return
	}
	go cl.writeLoop()
	log.Debug("client connected")
	defer log.Debug("client disconnected")
	s.read(ctx, cl)
	select {
	case s.gone <- cl:
	case <-ctx.Done(): // the loop closes every outbox as it stops
	}
	<-cl.done
}

// read passes the client's messages to the event loop until the connection
// fails or closes.
func (s *server) read(ctx context.Context, cl *client) {
	for {
		m, err := proto.Read(cl.c)
		if err != nil {
			if !errors.Is(err, io.EOF) && ctx.Err() == nil {
				cl.log.Debug("closing connection", "err", err)
			}
			return
		}
		if m.Version != proto.Version {
			cl.log.Debug("closing connection: message from another protocol version", "version", m.Version)
			return
		}
		cl.log.Debug("message", "type", m.Type) // never the payload: it may hold keystrokes
		select {
		case s.msgs <- clientMsg{cl, m}:
		case <-ctx.Done():
			return
		}
	}
}

// handshake reads the first frame, which must be hello within handshakeTimeout
// and in this server's protocol version, and answers it.
func (s *server) handshake(c *net.UnixConn, log *slog.Logger) bool {
	_ = c.SetReadDeadline(time.Now().Add(handshakeTimeout))
	m, err := proto.Read(c)
	if err != nil {
		log.Debug("no handshake", "err", err)
		return false
	}
	_ = c.SetReadDeadline(time.Time{})
	if m.Type != proto.TypeHello {
		log.Debug("first message was not hello", "type", m.Type)
		return false
	}
	reply := proto.Message{Version: proto.Version, Type: proto.TypeHello, RequestID: m.RequestID}
	if m.Version != proto.Version {
		log.Info("client speaks another protocol version", "client_protocol", m.Version)
		reply.Error = &proto.Error{
			Code:    proto.CodeVersionMismatch,
			Message: fmt.Sprintf("server speaks protocol %d (gomux %s), client speaks %d", proto.Version, s.version, m.Version),
		}
		_ = proto.Write(c, reply)
		return false
	}
	reply.Payload = mustJSON(proto.HelloReply{ServerVersion: s.version})
	return proto.Write(c, reply) == nil
}

func badRequest(typ string, err error) *proto.Error {
	return &proto.Error{Code: proto.CodeBadRequest, Message: typ + ": " + err.Error()}
}

// mustJSON marshals protocol payload structs, which cannot fail to encode.
func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}
