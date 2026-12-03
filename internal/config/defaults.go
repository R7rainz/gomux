package config

import "time"

// EscapeDelay is how long the client waits, after the byte ESC, for the rest
// of a key's sequence before taking it as the Escape key. Only terminals
// without the kitty keyboard protocol need it: with it, Escape is
// unambiguous. 10 ms is tmux's default.
const EscapeDelay = 10 * time.Millisecond

// Prefix is the key that starts a gomux command; the key after it says
// which. The maintainer chose one key, not a combination, on 2026-12-03
// (CLAUDE.md §6.9). Pressed twice, it types itself.
const Prefix = '`'

// KeyDetach, after the prefix, detaches this terminal from its session.
const KeyDetach = 'd'

// DefaultSession is the session plain gomux attaches to, creating it if it
// is missing.
const DefaultSession = "main"
