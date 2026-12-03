package server

import (
	"errors"
	"log/slog"
	"net"
	"sync/atomic"

	"github.com/R7rainz/gomux/internal/proto"
	"github.com/R7rainz/gomux/internal/term"
)

// outboxSize bounds what may wait for a client besides its one screen. A
// client that lets it fill has stopped reading, and is disconnected.
const outboxSize = 64

// client is a connection after its handshake. serveConn reads from it, and
// writeLoop sends its outbox.
type client struct {
	c    *net.UnixConn
	log  *slog.Logger
	out  chan outgoing // sent to and closed only by the event loop, which never waits on it (see send)
	done chan struct{} // closed when writeLoop returns

	// screenQueued is set while a screen marker waits in out, so at most one
	// does: a slow client skips screens instead of falling behind.
	screenQueued atomic.Bool

	session *session // the attached session, if any; owned by the event loop
}

// outgoing is a message for a client, or a marker for a pane's screen, which
// the writer takes when it gets to it, so the screen is as fresh as possible.
type outgoing struct {
	msg  proto.Message
	pane *term.Pane // non-nil: send this pane's screen instead of msg
}

func newClient(c *net.UnixConn, log *slog.Logger) *client {
	return &client{c: c, log: log, out: make(chan outgoing, outboxSize), done: make(chan struct{})}
}

// writeLoop sends the outbox in order until the event loop closes it, then
// closes the connection, which also ends the reader.
func (cl *client) writeLoop() {
	defer close(cl.done)
	defer cl.c.Close()
	failed := false
	for o := range cl.out {
		if failed {
			continue // drain until the loop, told by the reader, closes out
		}
		m := o.msg
		if o.pane != nil {
			cl.screenQueued.Store(false) // before the snapshot, so a later change queues another
			m = proto.Message{Version: proto.Version, Type: proto.TypePaneScreen, Payload: mustJSON(o.pane.Snapshot())}
		}
		err := proto.Write(cl.c, m)
		switch {
		case errors.Is(err, proto.ErrFrameTooLarge):
			// Nothing was written, so the stream is intact. A screen this
			// large takes pathological output (huge grapheme clusters).
			cl.log.Warn("not sending a message over the frame limit", "type", m.Type)
		case err != nil:
			failed = true
			cl.c.Close() // wakes the reader, which reports the client gone
		}
	}
}

// send queues o for cl without blocking. A client whose outbox is full has
// stopped reading, so it is disconnected rather than waited for.
func (s *server) send(cl *client, o outgoing) {
	if _, ok := s.clients[cl]; !ok {
		return
	}
	select {
	case cl.out <- o:
	default:
		cl.log.Info("disconnecting a client that stopped reading")
		s.drop(cl)
	}
}

// queueScreen queues se's screen for cl, unless one is already waiting.
func (s *server) queueScreen(cl *client, se *session) {
	if cl.screenQueued.CompareAndSwap(false, true) {
		s.send(cl, outgoing{pane: se.pane})
	}
}

// attachTo answers reply with se's name and attaches cl to se, at cl's
// size. Other clients showing se are detached: two terminals of different
// sizes would fight over the pane's size (brief 015, decision 2).
func (s *server) attachTo(cl *client, se *session, cols, rows int, reply proto.Message) {
	for other := range se.clients {
		if other != cl {
			s.detachClient(other)
		}
	}
	if err := se.pane.Resize(clampSize(cols, rows)); err != nil {
		cl.log.Debug("resizing on attach failed", "err", err)
	}
	reply.Payload = mustJSON(proto.SessionNewReply{Name: se.name})
	s.send(cl, outgoing{msg: reply})
	s.attach(cl, se) // after the reply, so the first screen follows it
}

// attach makes cl receive se's screen and send it input.
func (s *server) attach(cl *client, se *session) {
	if _, ok := s.clients[cl]; !ok {
		return
	}
	s.detach(cl)
	cl.session = se
	se.clients[cl] = struct{}{}
	s.uses++
	se.used = s.uses
	// Always queue: a screen still waiting may be the previous session's.
	cl.screenQueued.Store(true)
	s.send(cl, outgoing{pane: se.pane})
}

// detachClient detaches cl and tells it so, with its session's current
// name. Every detach goes this way: the prefix key, gomux detach, and
// another client attaching (brief 015, decision 3).
func (s *server) detachClient(cl *client) {
	se := cl.session
	if se == nil {
		return
	}
	s.detach(cl)
	s.send(cl, outgoing{msg: proto.Message{Version: proto.Version, Type: proto.TypeSessionDetached, Payload: mustJSON(proto.SessionName{Name: se.name})}})
}

func (s *server) detach(cl *client) {
	if cl.session != nil {
		delete(cl.session.clients, cl)
		s.uses++
		cl.session.used = s.uses
		cl.session = nil
	}
}

// drop forgets cl, and closes its outbox and its connection.
func (s *server) drop(cl *client) {
	if _, ok := s.clients[cl]; !ok {
		return
	}
	delete(s.clients, cl)
	s.detach(cl)
	close(cl.out)
	cl.c.Close() // unblocks a writer stuck on a client that doesn't read
}
