package client

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// startTimeout bounds how long DialOrStart waits for a server it started.
var startTimeout = 5 * time.Second

// DialOrStart connects to the server at path, starting one first if none is
// running (CLAUDE.md §6.1). The server is exe (gomux itself) run as
// "gomux server" with this process's environment, in a session of its own
// (setsid) so closing this terminal doesn't hang it up, in / so it keeps no
// directory busy, and with stdio on /dev/null. logPath, where that server
// writes why it couldn't start, is named in errors.
func DialOrStart(path, version, exe, logPath string) (*Conn, error) {
	c, err := Dial(path, version)
	if !errors.Is(err, ErrNoServer) {
		return c, err
	}
	cmd := exec.Command(exe, "server")
	cmd.Dir = "/"
	if _, set := os.LookupEnv("GOMUX_SOCKET"); set { // as resolved here: relative, it would mean /<name> there
		cmd.Env = append(os.Environ(), "GOMUX_SOCKET="+path)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting the server: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }() // also reaps it, should it die while we run

	deadline := time.After(startTimeout)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		c, err := Dial(path, version)
		if !errors.Is(err, ErrNoServer) {
			return c, err
		}
		select {
		case werr := <-exited:
			// A server that lost the start-up race to another exits too, once
			// the winner answers.
			if c, err := Dial(path, version); err == nil {
				return c, nil
			}
			return nil, fmt.Errorf("the server exited at start-up (%v); see %s", werr, logPath)
		case <-deadline:
			return nil, fmt.Errorf("the server didn't start within %v; see %s", startTimeout, logPath)
		case <-tick.C:
		}
	}
}
