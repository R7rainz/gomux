package config

import "time"

// EscapeDelay is how long the client waits, after the byte ESC, for the rest
// of a key's sequence before taking it as the Escape key. Only terminals
// without the kitty keyboard protocol need it: with it, Escape is
// unambiguous. 10 ms is tmux's default.
const EscapeDelay = 10 * time.Millisecond
