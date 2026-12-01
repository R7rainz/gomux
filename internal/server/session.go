package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/R7rainz/gomux/internal/proto"
	"github.com/R7rainz/gomux/internal/term"
)

// Limits on what clients send (CLAUDE.md §13).
const (
	maxCols, maxRows = 1000, 500 // an x/vt emulator takes about 119 MB at 1000x500
	maxNameLen       = 256
)

// frameInterval is the shortest time between two screens of one pane: about
// 60 a second (CLAUDE.md §6.3).
const frameInterval = time.Second / 60

// session is a named shell. Until windows exist (Phase 4) it has one pane.
type session struct {
	name    string
	created time.Time
	pane    *term.Pane
	clients map[*client]struct{} // attached; owned by the event loop
}

// newSession starts a session from a session.new payload.
func (s *server) newSession(payload json.RawMessage) (*session, *proto.Error) {
	var req proto.SessionNew
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, &proto.Error{Code: proto.CodeBadRequest, Message: "session.new: " + err.Error()}
	}
	if err := checkName(req.Name); err != nil {
		return nil, &proto.Error{Code: proto.CodeBadRequest, Message: err.Error()}
	}
	if !filepath.IsAbs(req.Dir) {
		return nil, &proto.Error{Code: proto.CodeBadRequest, Message: "the directory must be an absolute path"}
	}
	name := req.Name
	if name == "" {
		name = s.freeName()
	} else if s.find(name) != nil {
		return nil, &proto.Error{Code: proto.CodeFailed, Message: fmt.Sprintf("a session named %q already exists", name)}
	}
	shell := shellFrom(req.Env)
	cols, rows := clampSize(req.Cols, req.Rows)
	s.lastPaneID++
	p, err := term.StartPane(term.Spec{
		Path: shell,
		Args: []string{"-" + filepath.Base(shell)}, // a login shell, so the profile sets PATH
		Dir:  req.Dir,
		Env:  paneEnv(req.Env, shell, s.socket, s.lastPaneID),
		Cols: cols,
		Rows: rows,
	})
	if err != nil {
		return nil, &proto.Error{Code: proto.CodeFailed, Message: fmt.Sprintf("starting %s: %v", shell, err)}
	}
	se := &session{name: name, created: time.Now(), pane: p, clients: map[*client]struct{}{}}
	s.sessions = append(s.sessions, se)
	s.forwarders.Go(func() { s.forward(se) })
	s.log.Info("session started", "session", name, "shell", shell, "pid", p.Pid())
	return se, nil
}

// forward passes se's screen changes and its end to the event loop. After
// passing a change it waits frameInterval: changes meanwhile collapse into
// the one Changed holds, so a busy pane costs at most about 60 screens a
// second, and an idle one costs nothing.
func (s *server) forward(se *session) {
	p := se.pane
	for {
		select {
		case <-p.Changed():
			if !s.tell(s.changed, se) {
				return
			}
			time.Sleep(frameInterval)
		case <-p.Done():
			select { // the last output, if it hasn't been passed on yet
			case <-p.Changed():
				if !s.tell(s.changed, se) {
					return
				}
			default:
			}
			s.tell(s.exited, se)
			return
		}
	}
}

// tell sends se to the event loop, unless the server is stopping.
func (s *server) tell(ch chan<- *session, se *session) bool {
	select {
	case ch <- se:
		return true
	case <-s.ctx.Done():
		return false
	}
}

// end removes a session whose shell has exited, and tells its clients after
// any screen still queued for them. The server stops with its last session.
func (s *server) end(se *session) {
	s.sessions = slices.DeleteFunc(s.sessions, func(x *session) bool { return x == se })
	s.log.Info("session ended", "session", se.name, "status", se.pane.ExitState().String())
	for cl := range se.clients {
		s.detach(cl)
		s.send(cl, outgoing{msg: proto.Message{Version: proto.Version, Type: proto.TypeSessionClosed}})
	}
	if len(s.sessions) == 0 {
		s.log.Info("the last session ended; shutting down")
		s.stop()
	}
}

func (s *server) list() proto.SessionList {
	l := proto.SessionList{Sessions: []proto.SessionInfo{}}
	for _, se := range s.sessions {
		l.Sessions = append(l.Sessions, proto.SessionInfo{Name: se.name, Created: se.created, Attached: len(se.clients)})
	}
	return l
}

func (s *server) find(name string) *session {
	for _, se := range s.sessions {
		if se.name == name {
			return se
		}
	}
	return nil
}

// freeName is the lowest number not in use as a session name, as in tmux.
func (s *server) freeName() string {
	for n := 0; ; n++ {
		if name := strconv.Itoa(n); s.find(name) == nil {
			return name
		}
	}
}

// checkName rejects names that would garble `gomux ls`. Empty means "pick one".
func checkName(name string) error {
	if len(name) > maxNameLen {
		return fmt.Errorf("a session name can be at most %d bytes", maxNameLen)
	}
	if strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || (r >= 0x7f && r < 0xa0) }) {
		return errors.New("a session name can't contain control characters")
	}
	return nil
}

// shellFrom picks the session's shell: $SHELL from the client's environment
// if it is an absolute path to an executable file, otherwise /bin/sh, as tmux
// does (CLAUDE.md §6.6).
func shellFrom(env []string) string {
	sh := getenv(env, "SHELL")
	if fi, err := os.Stat(sh); err == nil && filepath.IsAbs(sh) && fi.Mode().IsRegular() && unix.Access(sh, unix.X_OK) == nil {
		return sh
	}
	return "/bin/sh"
}

// getenv returns key's value in env. The last one wins, as in os/exec.
func getenv(env []string, key string) string {
	v := ""
	for _, kv := range env {
		if k, val, ok := strings.Cut(kv, "="); ok && k == key {
			v = val
		}
	}
	return v
}

// paneEnv is a pane's environment (CLAUDE.md §6.6): the client's, without the
// variables that describe the outer terminal (programs would use features the
// emulator doesn't have), and with gomux's own. SHELL names the shell the pane
// runs, as in tmux, so programs that start $SHELL don't try a rejected one.
func paneEnv(env []string, shell, socket string, paneID int) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return slices.Contains(replacedVars, k) || strings.HasPrefix(k, "GHOSTTY_")
	})
	return append(out, "SHELL="+shell, "TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=gomux",
		"GOMUX="+socket, "GOMUX_PANE="+strconv.Itoa(paneID))
}

// replacedVars are removed from the client's environment, and the first ones
// set again by paneEnv. The rest name the terminal or multiplexer the client
// runs in: iTerm2, Terminal.app, kitty, WezTerm, Alacritty, VTE terminals,
// Konsole, Windows Terminal, tmux, screen and zellij (GHOSTTY_* go too).
var replacedVars = []string{
	"SHELL", "TERM", "COLORTERM", "TERM_PROGRAM", "GOMUX", "GOMUX_PANE",
	"TERM_PROGRAM_VERSION", "TERMINFO",
	"ITERM_SESSION_ID", "ITERM_PROFILE", "LC_TERMINAL", "LC_TERMINAL_VERSION", "TERM_SESSION_ID",
	"KITTY_WINDOW_ID", "KITTY_PID", "KITTY_PUBLIC_KEY",
	"WEZTERM_PANE", "WEZTERM_UNIX_SOCKET", "WEZTERM_EXECUTABLE",
	"ALACRITTY_WINDOW_ID", "ALACRITTY_SOCKET", "VTE_VERSION", "KONSOLE_VERSION",
	"WT_SESSION", "WT_PROFILE_ID", "TMUX", "TMUX_PANE", "STY",
	"ZELLIJ", "ZELLIJ_SESSION_NAME", "ZELLIJ_PANE_ID",
}

// clampSize caps a client's terminal size before it reaches an emulator,
// which allocates cols × rows cells (CLAUDE.md §13).
func clampSize(cols, rows int) (int, int) {
	return min(max(cols, 1), maxCols), min(max(rows, 1), maxRows)
}
