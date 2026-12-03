// Package proto is the wire format between the gomux client and server:
// length-prefixed JSON messages over a Unix socket (CLAUDE.md §6.8).
//
// Each frame is a 4-byte big-endian body length followed by a JSON Message.
// Read is a trust boundary: it never allocates before checking the length
// against MaxFrame, and any error means the stream must be closed, because
// after a bad frame the next frame boundary can't be found.
package proto

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

// Version is the protocol version, carried in every message's envelope.
// Bump it on any change an older peer would misread.
const Version = 1

// MaxFrame is the largest message body accepted or sent, in bytes.
const MaxFrame = 16 << 20

// ErrFrameTooLarge reports a frame body over MaxFrame.
var ErrFrameTooLarge = errors.New("proto: frame too large")

// Message is the envelope every frame carries. A request sets RequestID; its
// response repeats the request's Type and RequestID and carries either
// Payload or Error. An event has no RequestID.
type Message struct {
	Version   int             `json:"version"`
	Type      string          `json:"type"`
	RequestID string          `json:"request_id,omitempty"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	Error     *Error          `json:"error,omitempty"`
}

// Error is a failed response's error. It implements error.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// The handshake: a connection's first frame is a hello request, whose
// envelope Version is the client's protocol version.
const (
	TypeHello           = "hello"
	CodeVersionMismatch = "version_mismatch"
)

// Hello is the payload of the client's hello request.
type Hello struct {
	ClientVersion string `json:"client_version"`
}

// HelloReply is the payload of the server's successful hello response.
type HelloReply struct {
	ServerVersion string `json:"server_version"`
}

// Requests after the handshake.
const (
	TypeSessionList   = "session.list"   // reply payload: SessionList
	TypeSessionNew    = "session.new"    // payload SessionNew, reply SessionNewReply; the connection is then attached
	TypeSessionAttach = "session.attach" // payload SessionAttach, reply SessionNewReply; the connection is then attached
	TypeSessionKill   = "session.kill"   // payload SessionName; empty reply once the session's programs are gone
	TypeSessionRename = "session.rename" // payload SessionRename, empty reply
	TypeSessionDetach = "session.detach" // payload SessionDetach, empty reply: detach the clients of a pane's session
	TypeServerKill    = "server.kill"    // empty reply, then the server shuts down
	CodeUnknownType   = "unknown_type"
	CodeBadRequest    = "bad_request" // the request is malformed or invalid
	CodeFailed        = "failed"      // a valid request that couldn't be carried out
)

// Events: messages without a request ID, which get no reply. An attached
// client is one whose session.new or session.attach succeeded (CLAUDE.md §6.8).
const (
	TypePaneScreen      = "pane.screen"      // server → attached client: Screen
	TypeSessionClosed   = "session.closed"   // server → attached client: its session ended; no payload
	TypeSessionDetached = "session.detached" // server → client: it is no longer attached; SessionName, the session's current name
	TypeInputKey        = "input.key"        // attached client → server: Key
	TypeInputPaste      = "input.paste"      // attached client → server: Paste
	TypeClientResize    = "client.resize"    // attached client → server: Size
	TypeClientDetach    = "client.detach"    // attached client → server: detach me; no payload
)

// SessionList is the payload of a session.list reply.
type SessionList struct {
	Sessions []SessionInfo `json:"sessions"`
}

// SessionInfo describes one session; it gains fields as sessions do.
type SessionInfo struct {
	Name     string    `json:"name"`
	Created  time.Time `json:"created"`
	Attached int       `json:"attached"` // clients attached
}

// SessionNew is the payload of a session.new request.
type SessionNew struct {
	Name string   `json:"name,omitempty"` // empty: the server picks one
	Dir  string   `json:"dir"`            // absolute
	Cols int      `json:"cols"`
	Rows int      `json:"rows"`
	Env  []string `json:"env"` // the client's environment, for the session's shell
	// AttachExisting attaches to the session named Name if it exists,
	// rather than failing, as tmux's new-session -A does.
	AttachExisting bool `json:"attach_existing,omitempty"`
}

// SessionNewReply is the payload of a successful session.new or
// session.attach reply: the attached session's name.
type SessionNewReply struct {
	Name string `json:"name"`
}

// SessionAttach is the payload of a session.attach request. The session's
// other clients are detached, and its pane takes this client's size.
type SessionAttach struct {
	Name string `json:"name,omitempty"` // empty: the most recently used session
	Cols int    `json:"cols"`
	Rows int    `json:"rows"`
}

// SessionName names a session: the payload of session.kill and of the
// session.detached event.
type SessionName struct {
	Name string `json:"name"`
}

// SessionRename is the payload of a session.rename request.
type SessionRename struct {
	Name string `json:"name"`
	To   string `json:"to"`
}

// SessionDetach is the payload of a session.detach request: a pane's ID, as
// its GOMUX_PANE variable gives it.
type SessionDetach struct {
	Pane int `json:"pane"`
}

// Key is a key press. Code and Mod are ultraviolet's values (the key events
// of both Bubble Tea v2 and x/vt), pinned by internal/term's tests: a library
// upgrade that moves them is a protocol change.
type Key struct {
	Code rune   `json:"code"`
	Text string `json:"text,omitempty"` // what the key types, if anything
	Mod  uint16 `json:"mod,omitempty"`
	// From terminals that report alternate keys (the kitty keyboard
	// protocol); zero otherwise.
	Shifted rune `json:"shifted,omitempty"` // the key with shift, e.g. '!' for shift+1
	Base    rune `json:"base,omitempty"`    // the key on a US layout, e.g. 'c' for the Russian 'с'
}

// Paste is the payload of input.paste.
type Paste struct {
	Text string `json:"text"`
}

// Size is the payload of client.resize: the client's terminal size.
type Size struct {
	Cols int `json:"cols"`
	Rows int `json:"rows"`
}

// Write sends m as one frame, in a single w.Write call.
func Write(w io.Writer, m Message) error {
	var buf bytes.Buffer
	buf.Write([]byte{0, 0, 0, 0}) // length, filled in below
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false) // default escaping turns <, >, & into 6-byte sequences
	if err := enc.Encode(m); err != nil {
		return fmt.Errorf("proto: encode %q: %w", m.Type, err)
	}
	frame := bytes.TrimSuffix(buf.Bytes(), []byte("\n")) // Encode appends a newline
	n := len(frame) - 4
	if n > MaxFrame {
		return fmt.Errorf("%w: %d bytes", ErrFrameTooLarge, n)
	}
	binary.BigEndian.PutUint32(frame, uint32(n))
	_, err := w.Write(frame)
	return err
}

// Read reads one frame. It returns io.EOF only when the stream ends cleanly
// between frames; a frame cut short is io.ErrUnexpectedEOF.
func Read(r io.Reader) (Message, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return Message{}, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	if n == 0 {
		return Message{}, errors.New("proto: empty frame")
	}
	if n > MaxFrame {
		return Message{}, fmt.Errorf("%w: %d bytes", ErrFrameTooLarge, n)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return Message{}, err
	}
	var m Message
	if err := json.Unmarshal(body, &m); err != nil {
		return Message{}, fmt.Errorf("proto: bad message: %w", err)
	}
	if m.Type == "" {
		return Message{}, errors.New("proto: message has no type")
	}
	return m, nil
}
