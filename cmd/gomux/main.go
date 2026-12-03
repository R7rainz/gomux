// Command gomux is a terminal multiplexer and session manager for developers.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"syscall"
	"text/tabwriter"
	"time"

	"golang.org/x/sys/unix"

	"github.com/R7rainz/gomux/internal/client"
	"github.com/R7rainz/gomux/internal/config"
	"github.com/R7rainz/gomux/internal/proto"
	"github.com/R7rainz/gomux/internal/server"
	"github.com/R7rainz/gomux/internal/sock"
)

// version is set by release builds: go build -ldflags "-X main.version=v1.2.3".
var version string

// `gomux server` is deliberately missing: `gomux new` starts it (item 012).
var usage = fmt.Sprintf(`usage: gomux [command]

commands:
  (none)                          show the session %q here, creating it if it's missing
  new [name] [-c dir] [--force]   create a session and show it here
  attach [name] [--force]         show a session here (default: the one used last)
  detach                          inside a pane: detach the terminal showing its session
  ls                              list sessions
  kill <name>                     end a session and every program in it
  rename <old> <new>              rename a session
  kill-server                     stop the server and every session
  help                            print this
  --version                       print the version

In a session, press %[2]c then %[3]c to detach, or %[2]c twice to type one.
`, config.DefaultSession, config.Prefix, config.KeyDetach)

var (
	// errUsage means the flag package has already explained the problem.
	errUsage = errors.New("usage")
	// errFailed means the command has already said what went wrong.
	errFailed = errors.New("failed")
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		args = []string{""} // plain gomux
	}
	commands := map[string]func(args []string, stdout io.Writer) error{
		"":            cmdDefault,
		"new":         cmdNew,
		"attach":      cmdAttach,
		"detach":      cmdDetach,
		"ls":          cmdLs,
		"kill":        cmdKill,
		"rename":      cmdRename,
		"kill-server": cmdKillServer,
		"server":      cmdServer,
	}
	switch args[0] {
	case "--version", "-version":
		fmt.Fprintf(stdout, "gomux %s (protocol %d)\n", versionString(), proto.Version)
		return 0
	case "--help", "-help", "-h", "help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	cmd, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "gomux: unknown command %q\n%s", args[0], usage)
		return 2
	}
	if err := cmd(args[1:], stdout); err != nil {
		if errors.Is(err, errUsage) {
			return 2
		}
		if errors.Is(err, errFailed) {
			return 1
		}
		fmt.Fprintln(stderr, "gomux:", err)
		return 1
	}
	return 0
}

// cmdDefault is plain gomux: it shows the default session, creating it if
// it's missing, and starts the server if none is running (CLAUDE.md §5).
func cmdDefault(_ []string, stdout io.Writer) error {
	path, _, err := config.SocketPath()
	if err != nil {
		return err
	}
	size, err := here("gomux", path, false)
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	conn, err := dialOrStart(path)
	if err != nil {
		return err
	}
	defer conn.Close()
	return show(conn, stdout, proto.TypeSessionNew, proto.SessionNew{
		Name: config.DefaultSession, Dir: cwd, Cols: int(size.Col), Rows: int(size.Row), Env: os.Environ(),
		AttachExisting: true,
	})
}

// cmdNew creates a session running the user's shell and shows it on this
// terminal until the session ends, starting the server if none is running
// (CLAUDE.md §5, §6.1).
func cmdNew(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("gomux new", flag.ContinueOnError)
	dir := flags.String("c", "", "start the session in `dir` (default: the current directory)")
	force := flags.Bool("force", false, "run even inside a pane of the same server")
	name, err := parseWithName(flags, args)
	if err != nil {
		return err
	}
	path, _, err := config.SocketPath()
	if err != nil {
		return err
	}
	size, err := here("new", path, *force)
	if err != nil {
		return err
	}
	cwd := *dir
	if cwd == "" {
		if cwd, err = os.Getwd(); err != nil {
			return err
		}
	}
	if cwd, err = filepath.Abs(cwd); err != nil {
		return err
	}
	conn, err := dialOrStart(path)
	if err != nil {
		return err
	}
	defer conn.Close()
	return show(conn, stdout, proto.TypeSessionNew, proto.SessionNew{
		Name: name, Dir: cwd, Cols: int(size.Col), Rows: int(size.Row), Env: os.Environ(),
	})
}

// cmdAttach shows an existing session on this terminal, taking it over from
// any other terminal showing it.
func cmdAttach(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("gomux attach", flag.ContinueOnError)
	force := flags.Bool("force", false, "run even inside a pane of the same server")
	name, err := parseWithName(flags, args)
	if err != nil {
		return err
	}
	path, _, err := config.SocketPath()
	if err != nil {
		return err
	}
	size, err := here("attach", path, *force)
	if err != nil {
		return err
	}
	conn, err := client.Dial(path, versionString())
	if err != nil {
		return dialError(err, path)
	}
	defer conn.Close()
	return show(conn, stdout, proto.TypeSessionAttach, proto.SessionAttach{Name: name, Cols: int(size.Col), Rows: int(size.Row)})
}

// parseWithName parses a command's flags and at most one session name, which
// the flags may also follow: gomux new api -c dir.
func parseWithName(flags *flag.FlagSet, args []string) (string, error) {
	if err := flags.Parse(args); err != nil {
		return "", errUsage
	}
	if flags.NArg() == 0 {
		return "", nil
	}
	name := flags.Arg(0)
	if err := flags.Parse(flags.Args()[1:]); err != nil {
		return "", errUsage
	}
	if flags.NArg() > 0 {
		return "", fmt.Errorf("%s takes at most one session name", flags.Name())
	}
	return name, nil
}

// here checks that this terminal can show a session: it isn't a pane of the
// same server, unless force, and stdin and stdout are a terminal, whose size
// it returns.
func here(cmd, path string, force bool) (*unix.Winsize, error) {
	if g := os.Getenv("GOMUX"); !force && g != "" && filepath.Clean(g) == filepath.Clean(path) {
		way := "use --force"
		if cmd == "gomux" { // plain gomux has no flags
			way = "use gomux attach --force " + config.DefaultSession
		}
		return nil, errors.New("this is a pane of the same server: sessions should be nested with care; unset GOMUX, or " + way)
	}
	if _, err := unix.IoctlGetWinsize(int(os.Stdin.Fd()), unix.TIOCGWINSZ); err != nil {
		return nil, fmt.Errorf("%s needs a terminal: stdin isn't one", cmd)
	}
	size, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return nil, fmt.Errorf("%s needs a terminal: stdout isn't one", cmd)
	}
	return size, nil
}

// dialOrStart connects to the server, starting it if none is running.
func dialOrStart(path string) (*client.Conn, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	state, err := config.StateDir()
	if err != nil {
		return nil, err
	}
	return client.DialOrStart(path, versionString(), exe, filepath.Join(state, "server.log"))
}

// show sends a request that attaches conn to a session (session.new or
// session.attach), then shows the session on this terminal until it ends or
// this terminal detaches.
func show(conn *client.Conn, stdout io.Writer, typ string, req any) error {
	if _, err := conn.Request(typ, req); err != nil {
		return err
	}
	// From here this process only draws: collect each frame's garbage sooner,
	// and keep fewer per-CPU caches of free memory (brief 014 measured both).
	debug.SetGCPercent(50)
	runtime.GOMAXPROCS(2)
	ended, err := conn.Attach(os.Stdin, os.Stdout, os.Environ())
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "[%s]\n", ended) // the terminal is restored by now
	if ended.How != client.Exited && ended.How != client.Detached {
		return errFailed
	}
	return nil
}

// cmdDetach, run in a pane, detaches the terminal showing the pane's
// session. It asks the server that owns the pane, which $GOMUX names, not
// the one this shell would pick (brief 015, decision 7).
func cmdDetach(args []string, _ io.Writer) error {
	if len(args) > 0 {
		return errors.New("detach takes no arguments")
	}
	path, pane := os.Getenv("GOMUX"), os.Getenv("GOMUX_PANE")
	if path == "" || pane == "" {
		return errors.New("detach works inside a gomux pane: GOMUX and GOMUX_PANE aren't set")
	}
	id, err := strconv.Atoi(pane)
	if err != nil {
		return fmt.Errorf("GOMUX_PANE is %q, not a pane ID", pane)
	}
	conn, err := client.Dial(path, versionString())
	if err != nil {
		return dialError(err, path)
	}
	defer conn.Close()
	_, err = conn.Request(proto.TypeSessionDetach, proto.SessionDetach{Pane: id})
	return err
}

// cmdKill ends a session and returns once its programs are gone.
func cmdKill(args []string, _ io.Writer) error {
	if len(args) != 1 {
		return errors.New("usage: gomux kill <name>")
	}
	conn, err := dialRunning()
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Request(proto.TypeSessionKill, proto.SessionName{Name: args[0]})
	if errors.Is(err, io.EOF) {
		// The server stopped meanwhile, and it closes connections only once
		// every pane is gone (CLAUDE.md §6.3): the session is gone too.
		return nil
	}
	return err
}

func cmdRename(args []string, _ io.Writer) error {
	if len(args) != 2 {
		return errors.New("usage: gomux rename <old> <new>")
	}
	conn, err := dialRunning()
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Request(proto.TypeSessionRename, proto.SessionRename{Name: args[0], To: args[1]})
	return err
}

// dialRunning connects to the running server, never starting one.
func dialRunning() (*client.Conn, error) {
	path, _, err := config.SocketPath()
	if err != nil {
		return nil, err
	}
	conn, err := client.Dial(path, versionString())
	if err != nil {
		return nil, dialError(err, path)
	}
	return conn, nil
}

func cmdLs(args []string, stdout io.Writer) error {
	if len(args) > 0 {
		return errors.New("ls takes no arguments")
	}
	conn, err := dialRunning()
	if err != nil {
		return err
	}
	defer conn.Close()
	reply, err := conn.Request(proto.TypeSessionList, nil)
	if err != nil {
		return err
	}
	var list proto.SessionList
	if err := json.Unmarshal(reply.Payload, &list); err != nil {
		return err
	}
	if len(list.Sessions) == 0 {
		fmt.Fprintln(stdout, "no sessions")
	}
	w := tabwriter.NewWriter(stdout, 0, 0, 3, ' ', 0)
	for _, s := range list.Sessions {
		line := client.Printable(s.Name) + "\tcreated " + s.Created.Local().Format("2006-01-02 15:04")
		if s.Attached > 0 {
			line += "\t(attached)"
		}
		fmt.Fprintln(w, line)
	}
	return w.Flush()
}

func cmdKillServer(args []string, stdout io.Writer) error {
	if len(args) > 0 {
		return errors.New("kill-server takes no arguments")
	}
	path, _, err := config.SocketPath()
	if err != nil {
		return err
	}
	conn, err := client.Dial(path, versionString())
	if vm, ok := errors.AsType[*client.VersionMismatchError](err); ok {
		return stopOldServer(vm.PID, path, stdout)
	}
	if err != nil {
		return dialError(err, path)
	}
	defer conn.Close()
	if _, err := conn.Request(proto.TypeServerKill, nil); err != nil {
		return err
	}
	return conn.Wait() // the server closes our connection only after removing its socket
}

// stopOldServer stops a server from another protocol version, which can't be
// asked over the socket, with SIGTERM (its graceful shutdown). pid comes from
// the kernel and was checked to belong to this user when we connected.
func stopOldServer(pid int, path string, stdout io.Writer) error {
	if pid <= 1 { // kill(0) or kill(-1) would signal whole process groups
		return fmt.Errorf("can't stop the old server: the kernel reported pid %d", pid)
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return fmt.Errorf("stopping the old server (pid %d): %w", pid, err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(stdout, "stopped the old gomux server (pid %d)\n", pid)
			return nil
		}
	}
	return fmt.Errorf("sent SIGTERM to the old server (pid %d), but it is still running", pid)
}

func dialError(err error, path string) error {
	if errors.Is(err, client.ErrNoServer) {
		return fmt.Errorf("no server running on %s", path)
	}
	return err
}

func cmdServer(args []string, _ io.Writer) error {
	flags := flag.NewFlagSet("gomux server", flag.ContinueOnError)
	foreground := flags.Bool("foreground", false, "log to stderr instead of the log file")
	level := flags.String("log-level", cmp.Or(os.Getenv("GOMUX_LOG_LEVEL"), "info"), "debug, info, warn or error")
	if err := flags.Parse(args); err != nil {
		return errUsage
	}
	if flags.NArg() > 0 {
		return errors.New("server takes no arguments")
	}
	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(*level)); err != nil {
		return fmt.Errorf("bad log level %q: use debug, info, warn or error", *level)
	}
	log, closeLog, err := openLog(*foreground, lvl)
	if err != nil {
		return err
	}
	defer closeLog()

	ln, path, err := listen()
	if err != nil {
		switch {
		case *foreground: // the error goes to stderr
		case errors.Is(err, sock.ErrRunning): // lost a start-up race; its client uses the winner
			log.Info("not starting: another server is already running", "socket", path)
		default: // an autostarted server's stderr is /dev/null
			log.Error("server failed to start", "err", err)
		}
		return err
	}
	handleHangups()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Info("server started", "socket", path, "pid", os.Getpid(), "version", versionString(), "protocol", proto.Version)
	return server.Serve(ctx, ln, versionString(), log)
}

func listen() (*net.UnixListener, string, error) {
	path, ownDir, err := config.SocketPath()
	if err != nil {
		return nil, "", err
	}
	ln, err := sock.Listen(path, ownDir)
	return ln, path, err
}

// handleHangups lets the server outlive the terminal that started it. It
// catches and discards SIGHUP rather than ignoring it: an ignored signal stays
// ignored in every program the server starts, and pane programs must still
// die from Term.Kill's hang-up (CLAUDE.md §6.6).
func handleHangups() {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGHUP)
}

// openLog returns the server's logger: stderr with --foreground, otherwise
// server.log in the state directory (0600 in a 0700 directory).
func openLog(foreground bool, lvl slog.Level) (*slog.Logger, func(), error) {
	opts := &slog.HandlerOptions{Level: lvl}
	if foreground {
		return slog.New(slog.NewTextHandler(os.Stderr, opts)), func() {}, nil
	}
	dir, err := config.StateDir()
	if err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	path := filepath.Join(dir, "server.log")
	flags := os.O_CREATE | os.O_WRONLY | os.O_APPEND
	if fi, err := os.Stat(path); err == nil && fi.Size() > 10<<20 {
		flags |= os.O_TRUNC // shortcut: truncated at start when over 10 MB; add rotation if anyone needs history
	}
	f, err := os.OpenFile(path, flags, 0o600)
	if err != nil {
		return nil, nil, err
	}
	if err := f.Chmod(0o600); err != nil { // in case an older file was looser
		f.Close()
		return nil, nil, err
	}
	return slog.New(slog.NewTextHandler(f, opts)), func() { f.Close() }, nil
}

// versionString prefers the release-stamped version, then the module version
// Go embeds (go install …@vX, or git-derived for local builds), then "dev".
func versionString() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "dev"
}
