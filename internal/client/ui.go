package client

import (
	"encoding/json"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"

	"github.com/R7rainz/gomux/internal/config"
	"github.com/R7rainz/gomux/internal/proto"
)

// How an attached session ended.
const (
	Exited       = "exited"        // the session's program exited
	ServerExited = "server exited" // the connection to the server dropped
	Terminated   = "terminated"    // the client was told to stop (SIGTERM, SIGINT)
	Detached     = "detached"      // this terminal detached, or another took the session; it runs on
)

// Ended is how an attached session ended, with the session's name when it
// was detached, as the server gave it.
type Ended struct {
	How     string
	Session string
}

// String is what the caller prints between brackets once the terminal is
// restored, as tmux does: "[exited]", or "[detached (from session main)]".
func (e Ended) String() string {
	if e.How == Detached && e.Session != "" {
		return "detached (from session " + Printable(e.Session) + ")"
	}
	return e.How
}

// answerWait is how long Attach waits for the terminal to answer its
// start-up queries before drawing anyway. Terminals answer at once; this only
// covers one that never does.
const answerWait = time.Second

// crashed is a panic in readEvents, and its stack.
type crashed struct {
	v  any
	at []byte
}

// Attach shows the session this connection is attached to (after
// session.new) on the terminal in and out, whose environment is env, and
// sends it the user's keys, pastes and size, until the session ends, the
// terminal detaches, the connection drops or the client is told to stop.
// The terminal is restored before Attach returns how it ended, or before a
// panic goes on.
//
// The prefix key (config.Prefix) is gomux's own: the key after it is a
// command, or, if it is the prefix again, typed.
func (c *Conn) Attach(in, out *os.File, env []string) (_ Ended, err error) {
	o := &output{File: out}
	t := uv.NewTerminal(uv.NewConsole(in, o, env), &uv.Options{EventTimeout: config.EscapeDelay, LookupKeys: true})
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(stop)
	if err := t.Start(); err != nil {
		o.muted.Store(true)
		_ = t.Stop() // Start can fail after making the terminal raw
		return Ended{}, err
	}
	v := &view{scr: t.Screen()}
	defer func() {
		v.awaitAnswer(t.Events())
		o.muted.Store(true) // ultraviolet's own reset would move the cursor to the bottom row
		if _, werr := out.WriteString(v.restore()); err == nil {
			err = werr
		}
		if serr := t.Stop(); err == nil {
			err = serr
		}
	}()

	// Start asked the terminal whether it measures characters by grapheme
	// (mode 2027), and ultraviolet takes the answer on its own goroutine by
	// writing to the screen, which isn't safe alongside this one. So the
	// screen stays untouched until the terminal answers a later question:
	// its device attributes, which every terminal reports. Whether it can
	// synchronize output (mode 2026) is asked on the way.
	if _, err := t.Write([]byte(ansi.RequestModeSynchronizedOutput + ansi.RequestPrimaryDeviceAttributes)); err != nil {
		return Ended{}, err
	}
	late := time.After(answerWait)

	prefixed := false        // the prefix was pressed: the next key says what to do
	events := make(chan any) // from the server: a proto.Screen, Ended or crashed
	done := make(chan struct{})
	defer close(done)
	go c.readEvents(events, done)
	for {
		var err error
		select {
		case ev := <-t.Events():
			switch ev := ev.(type) {
			case uv.KeyPressEvent:
				switch {
				case prefixed:
					prefixed = false
					switch {
					case isKey(ev, config.Prefix): // pressed twice: typed once
						c.send(proto.TypeInputKey, keyOf(ev))
					case isKey(ev, config.KeyDetach): // the server confirms with session.detached
						c.send(proto.TypeClientDetach, nil)
					} // any other key, Escape included, cancels, and isn't typed
				case isKey(ev, config.Prefix):
					prefixed = true
				default:
					c.send(proto.TypeInputKey, keyOf(ev))
				}
			case uv.PasteEvent:
				prefixed = false // a paste cancels the prefix, and is pasted
				c.send(proto.TypeInputPaste, proto.Paste{Text: ev.Content})
			case uv.WindowSizeEvent:
				c.send(proto.TypeClientResize, proto.Size{Cols: ev.Width, Rows: ev.Height})
				err = v.resize(ev.Width, ev.Height)
			case uv.ModeReportEvent:
				v.mode(ev)
			case uv.PrimaryDeviceAttributesEvent:
				v.answered = true
				err = v.start()
			}
		case <-late:
			if !v.ready {
				// From now on ultraviolet must not take a mode-2027 answer by
				// writing to the screen: fixing the width method stops it.
				v.scr.SetWidthMethod(ansi.WcWidth)
			}
			err = v.start()
		case ev := <-events:
			switch ev := ev.(type) {
			case proto.Screen:
				err = v.show(ev)
			case Ended:
				return ev, nil
			case crashed:
				panic(fmt.Sprintf("reading events: %v\n\n%s", ev.v, ev.at))
			}
		case <-stop:
			return Ended{How: Terminated}, nil
		}
		if err != nil {
			return Ended{}, err
		}
	}
}

// readEvents passes the server's events to events until the session ends,
// the connection drops or done closes. A panic in this goroutine would end
// the client with the terminal still raw, so it is passed on for Attach to
// raise once the terminal is restored.
func (c *Conn) readEvents(events chan<- any, done <-chan struct{}) {
	send := func(ev any) bool {
		select {
		case events <- ev:
			return true
		case <-done:
			return false
		}
	}
	defer func() {
		if r := recover(); r != nil {
			send(crashed{r, debug.Stack()})
		}
	}()
	for {
		m, err := proto.Read(c.c)
		if err != nil {
			send(Ended{How: ServerExited})
			return
		}
		switch m.Type {
		case proto.TypePaneScreen:
			var s proto.Screen
			if json.Unmarshal(m.Payload, &s) == nil && !send(s) {
				return
			}
		case proto.TypeSessionClosed:
			send(Ended{How: Exited})
			return
		case proto.TypeSessionDetached:
			var sn proto.SessionName
			_ = json.Unmarshal(m.Payload, &sn) // without a name, the message just lacks it
			send(Ended{How: Detached, Session: sn.Name})
			return
		}
	}
}

// send writes an event (a message without a request ID), with no payload if
// payload is nil. A failed write is left to readEvents, which sees the
// connection drop.
func (c *Conn) send(typ string, payload any) {
	m := proto.Message{Version: proto.Version, Type: typ}
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return
		}
		m.Payload = b
	}
	_ = proto.Write(c.c, m)
}

// isKey reports whether k is the key r with no modifier but the lock keys,
// which say nothing about what was meant: Alt+r is not r.
func isKey(k uv.KeyPressEvent, r rune) bool {
	return k.Code == r && k.Mod&^(uv.ModCapsLock|uv.ModNumLock|uv.ModScrollLock) == 0
}

// view is the user's terminal while attached: the pane's latest screen,
// drawn full-window on the alternate screen. The mouse stays the
// terminal's, so its own text selection keeps working (CLAUDE.md §6.7).
type view struct {
	scr         *uv.TerminalScreen
	screen      proto.Screen
	cols, rows  int  // the terminal's size
	answered    bool // the terminal answered the start-up queries
	ready       bool // set up and drawing: the screen is this goroutine's
	styled      bool // a cursor style was sent, so the terminal's own goes back at the end
	sync        bool // the terminal can synchronize output (mode 2026)
	unicodeCore bool // ultraviolet turned on grapheme widths (mode 2027), so they go off at the end
}

// start sets the terminal up and draws, once.
func (v *view) start() error {
	if v.ready {
		return nil
	}
	v.ready = true
	v.scr.SetSynchronizedUpdates(v.sync)
	v.scr.EnterAltScreen()
	v.scr.EnableBracketedPaste()
	// Distinct codes for keys such as shift+tab and ctrl+i, and the shifted and
	// base keys that keyOf passes on, from terminals that can (kitty's protocol,
	// or xterm's modifyOtherKeys).
	_, _ = v.scr.WriteString(ansi.SetModifyOtherKeys2 + ansi.PushKittyKeyboard(ansi.KittyDisambiguateEscapeCodes|ansi.KittyReportAlternateKeys))
	if v.cols > 0 && v.rows > 0 {
		v.scr.Resize(v.cols, v.rows)
	}
	return v.draw()
}

func (v *view) show(s proto.Screen) error {
	v.screen = s
	return v.draw()
}

func (v *view) resize(cols, rows int) error {
	v.cols, v.rows = cols, rows
	if !v.ready {
		return nil
	}
	v.scr.Resize(cols, rows)
	return v.draw()
}

func (v *view) mode(r uv.ModeReportEvent) {
	switch {
	case r.Mode == ansi.ModeSynchronizedOutput && (r.Value == ansi.ModeReset || r.Value == ansi.ModePermanentlySet):
		v.sync = true
		if v.ready {
			v.scr.SetSynchronizedUpdates(true)
		}
	case r.Mode == ansi.ModeUnicodeCore && r.Value == ansi.ModeReset:
		v.unicodeCore = true
	}
}

// awaitAnswer waits, briefly, for the terminal's answer to the start-up
// queries if it hasn't come yet: arriving after the client, it would be
// typed into the user's shell.
func (v *view) awaitAnswer(events <-chan uv.Event) {
	timeout := time.After(answerWait)
	for !v.answered {
		select {
		case ev := <-events:
			_, v.answered = ev.(uv.PrimaryDeviceAttributesEvent)
		case <-timeout:
			return
		}
	}
}

// draw writes what changed on the screen to the terminal.
func (v *view) draw() error {
	if !v.ready {
		return nil
	}
	if placeCursor(v.scr, v.screen) {
		v.styled = true
	}
	return v.scr.Display(uv.DrawableFunc(func(scr uv.Screen, _ uv.Rectangle) { drawScreen(scr, v.screen) }))
}

// restore undoes what start and ultraviolet did to the terminal, as Bubble
// Tea did: the keyboard flags popped on the screen that pushed them, the
// main screen back with the cursor where it was, and the cursor shown in the
// terminal's own style.
func (v *view) restore() string {
	var b strings.Builder
	if v.ready {
		b.WriteString(ansi.ResetModifyOtherKeys + ansi.PopKittyKeyboard(1))
		if v.styled {
			b.WriteString(ansi.SetCursorStyle(0))
		}
		b.WriteString(ansi.ResetModeAltScreenSaveCursor + ansi.ResetModeBracketedPaste)
	}
	if v.unicodeCore {
		b.WriteString(ansi.ResetModeUnicodeCore)
	}
	b.WriteString(ansi.ShowCursor)
	return b.String()
}

// output is the user's terminal as ultraviolet writes to it, muted once
// Attach restores the terminal itself: ultraviolet's own reset, on Stop,
// moves the cursor to the bottom row, which would print "[exited]" there
// rather than below the user's last command.
type output struct {
	*os.File
	muted atomic.Bool
}

func (o *output) Write(p []byte) (int, error) {
	if o.muted.Load() {
		return len(p), nil
	}
	return o.File.Write(p)
}

// keyOf is a key press as the server takes it: ultraviolet's key codes and
// modifier bits, which the server's emulator shares (pinned by
// TestKeyCodesArePinned), with the shifted and base codes that terminals
// with the kitty keyboard protocol report.
func keyOf(k uv.KeyPressEvent) proto.Key {
	return proto.Key{Code: k.Code, Text: k.Text, Mod: uint16(k.Mod), Shifted: k.ShiftedCode, Base: k.BaseCode}
}
