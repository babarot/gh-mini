// Command gh-mini serves a directory as a small, local GitHub.
package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/google/shlex"

	"github.com/babarot/gh-mini/internal/instance"
	"github.com/babarot/gh-mini/internal/server"
	"github.com/babarot/gh-mini/internal/version"
)

const usage = `gh-mini serves a directory as a small, local GitHub: a file tree, directory
pages with their README, and Markdown and code rendered as GitHub does.
Files git ignores are shown too, marked "local".

Usage:
  gh-mini [flags] [DIR | FILE]
  gh-mini --list
  gh-mini --shutdown [PORT | DIR...]

One gh-mini serves every directory on a port, each under its own path.
A gh-mini given a port one serves on already opens its directory there,
and serves it until ^C. A FILE in a directory served there is opened in
it. ^C in the gh-mini that started the server stops every directory.

With --background, it returns once serving, and keeps serving the
directory until --shutdown names it. Started so, the server writes what
it tells to $XDG_STATE_HOME/gh-mini/logs/PORT.log, and says where.

With a FILE, the current directory is served when it holds the file,
unless it is your home directory or /, and the file is opened.

The page is opened with the command in $BROWSER, when set, or else in the
system's browser.

--list prints the directories served, a port, the GitHub repository of
its origin, if any, and a directory to a line. --shutdown stops the
gh-mini on the ports, or serving the directories, given, or, given none,
the directories on the lines of --list read from stdin, so that one can
be picked to stop:

  gh-mini --list | fzf | gh-mini --shutdown

Themes are CSS files in %s.

Flags:
`

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if _, ok := errors.AsType[usageError](err); ok {
			// The flag package has told what is wrong already
			os.Exit(2)
		}
		if code, ok := errors.AsType[exitCode](err); ok {
			os.Exit(int(code))
		}
		fmt.Fprintln(os.Stderr, "gh-mini:", err)
		os.Exit(1)
	}
}

// config is what the command line asks for.
type config struct {
	port        int
	previewPort int
	host        string
	noOpen      bool
	background  bool
	noReload    bool
	noChanges   bool
	theme       string
	// translations are the layouts translations are named by, as
	// --translations takes them
	translations string
	skip         []string
	themesDir    string
	version      bool
	list         bool
	shutdown     bool
	// target is the directory or file to serve, "" for the current
	// directory.
	target string
	// stop are the ports and directories given to --shutdown.
	stop []string
	// explicitServer are the flags of the server given, and explicitDir
	// tells whether one of a directory's was
	explicitServer []string
	explicitDir    bool
}

// usageError is a flag the flag package could not parse.
type usageError struct{ error }

// parseArgs reads the command line, args without the program name. Usage
// and what is wrong with the flags are written to stderr. With -h, it
// returns flag.ErrHelp.
func parseArgs(args []string, stderr io.Writer) (config, error) {
	c := config{themesDir: defaultThemesDir(), translations: os.Getenv("GH_MINI_TRANSLATIONS")}
	var skip string
	fs := flag.NewFlagSet("gh-mini", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.IntVar(&c.port, "p", 6419, "")
	fs.IntVar(&c.port, "port", 6419, "port of the gh-mini to serve the directory, started on it when there is none; 0 starts one on a free port")
	fs.StringVar(&c.host, "host", "localhost", "address to listen on")
	fs.IntVar(&c.previewPort, "preview-port", 0, "port for HTML previews; 0 picks a free one")
	fs.BoolVar(&c.noOpen, "no-open", false, "do not open the browser")
	fs.BoolVar(&c.background, "b", false, "")
	fs.BoolVar(&c.background, "background", false, "return once serving, and keep serving the directory until --shutdown")
	fs.BoolVar(&c.noReload, "no-reload", false, "do not reload pages when files change")
	fs.BoolVar(&c.noChanges, "no-changes", false, "do not read what changed since the last commit")
	fs.StringVar(&c.theme, "theme", os.Getenv("GH_MINI_THEME"), "theme to use until one is picked in the page ($GH_MINI_THEME)")
	fs.Func("translations", `how translations are named: "off", or by commas "suffix" (guide.ja.md, the default), "dir" (ja/guide.md) and templates such as "{name}_{lang}" ($GH_MINI_TRANSLATIONS)`, func(v string) error {
		c.translations = v
		return server.CheckTranslations(v)
	})
	fs.StringVar(&skip, "skip", ".git,node_modules,.DS_Store", "comma-separated names left out of the tree")
	fs.StringVar(&c.themesDir, "theme-dir", c.themesDir, "directory of themes")
	fs.BoolVar(&c.version, "version", false, "print the version")
	fs.BoolVar(&c.list, "list", false, "print the directories the gh-mini running serve: port, GitHub repository and directory")
	fs.BoolVar(&c.shutdown, "shutdown", false, "stop the gh-mini on the ports, or serving the directories, given, or the lines of --list in stdin")
	fs.Usage = func() {
		fmt.Fprintf(stderr, usage, c.themesDir)
		fs.VisitAll(func(f *flag.Flag) {
			if f.Usage == "" {
				return
			}
			name := "--" + f.Name
			switch f.Name {
			case "port":
				name = "-p, --port"
			case "background":
				name = "-b, --background"
			}
			fmt.Fprintf(stderr, "  %-18s %s", name, f.Usage)
			if f.DefValue != "" && f.DefValue != "false" {
				fmt.Fprintf(stderr, " (default %q)", f.DefValue)
			}
			fmt.Fprintln(stderr)
		})
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return c, err
		}
		return c, usageError{err}
	}
	c.skip = splitList(skip)
	fs.Visit(func(f *flag.Flag) {
		switch {
		case slices.Contains(serverFlags, f.Name):
			c.explicitServer = append(c.explicitServer, f.Name)
		case slices.Contains(dirFlags, f.Name):
			c.explicitDir = true
		}
	})
	// --translations is checked as it is parsed, the environment's here
	if err := server.CheckTranslations(c.translations); err != nil {
		return c, fmt.Errorf("$GH_MINI_TRANSLATIONS: %w", err)
	}
	switch {
	case c.list && c.shutdown:
		return c, errors.New("--list and --shutdown cannot be given together")
	case c.list && fs.NArg() > 0:
		return c, errors.New("--list takes no arguments")
	case c.shutdown:
		c.stop = fs.Args()
		return c, nil
	case fs.NArg() > 1:
		fs.Usage()
		return c, errors.New("too many arguments")
	}
	c.target = fs.Arg(0)
	return c, nil
}

func run(args []string, stdout, stderr io.Writer) error {
	return runCtx(context.Background(), args, stdout, stderr)
}

// runCtx runs gh-mini until ^C, or until ctx is done.
func runCtx(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	c, err := parseArgs(args, stderr)
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	if err != nil {
		return err
	}
	if c.version {
		fmt.Fprintln(stdout, "gh-mini", version.String())
		return nil
	}
	if c.list {
		return list(stdout)
	}
	if c.shutdown {
		var stop []stopTarget
		for _, arg := range c.stop {
			stop = append(stop, parseTarget(arg))
		}
		if len(stop) == 0 {
			if stop, err = readTargets(os.Stdin); err != nil {
				return err
			}
		}
		return shutdown(stop, stderr)
	}
	root, open, err := resolve(c.target)
	if err != nil {
		return err
	}
	req := instance.OpenRequest{
		Root: root,
		Path: open,
		Options: instance.DirOptions{
			Skip:         c.skip,
			Translations: c.translations,
			NoChanges:    c.noChanges,
			NoReload:     c.noReload,
		},
		Explicit:   c.explicitDir,
		Background: c.background,
	}
	// Started again only to serve: what is wrong with the target is told
	// by the one started first
	ready, backgrounded := backgrounded()

	// The port picks the server. Looking for one and starting one is done
	// by one gh-mini at a time, or two typed at once would both start one;
	// port 0 asks for a server of its own on a free port
	unlock := func() {}
	if c.port != 0 {
		states, err := instance.Dir()
		if err != nil {
			return err
		}
		lock, err := instance.Lock(states, c.port)
		if err != nil {
			return err
		}
		unlock = sync.OnceFunc(lock)
		defer unlock()
		if in := onPort(states, c.port); in != nil {
			return openIn(ctx, in, c, req, unlock, stdout, stderr)
		}
	}
	if c.background && !backgrounded {
		// The gh-mini started looks again once it holds the lock
		unlock()
		return background(args, stdout, stderr)
	}

	ln, err := net.Listen("tcp", net.JoinHostPort(c.host, strconv.Itoa(c.port)))
	if err != nil {
		// Taken outside the lock, as by a gh-mini of a version without it
		if states, derr := instance.Dir(); derr == nil && c.port != 0 {
			if in := onPort(states, c.port); in != nil {
				return openIn(ctx, in, c, req, unlock, stdout, stderr)
			}
		}
		return fmt.Errorf("%w; give gh-mini another port with -p", err)
	}
	// In the background, what it tells goes to a log as well, and only
	// there once the gh-mini that started it has returned. ready writes
	// to the terminal only
	tty, ttyErr := stdout, stderr
	var logged *logFile
	if backgrounded {
		addr, _ := ln.Addr().(*net.TCPAddr)
		if logged, err = openLog(addr.Port); err != nil {
			fmt.Fprintln(stderr, "gh-mini: what it tells from now on is lost:", err)
		} else {
			defer logged.Close()
			stdout, stderr = logged.writer(stdout), logged.writer(stderr)
			// The time is the log's, on every line
			log.SetFlags(0)
			log.SetOutput(stderr)
			_ = debug.SetCrashOutput(logged.f, debug.CrashOptions{})
		}
	}
	// HTML previews come from a second port, at an origin of the
	// directory's own under localhost; without it they are shown as code.
	// It listens on this machine whatever --host says, as the browser
	// takes a name under localhost for this machine
	pln, err := net.Listen("tcp", net.JoinHostPort("localhost", strconv.Itoa(c.previewPort)))
	if err != nil {
		fmt.Fprintln(stderr, "gh-mini: HTML previews are off:", err)
		pln = nil
	}

	sopts := server.ServerOptions{
		Theme:     c.theme,
		ThemesDir: c.themesDir,
		Version:   version.String(),
		Revision:  version.Revision(),
		Hosts:     hostNames(c.host, ln.Addr()),
	}
	if pln != nil {
		addr, _ := pln.Addr().(*net.TCPAddr)
		sopts.PreviewPort = addr.Port
	}
	site := server.NewSite(sopts)
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	dirs := newRegistry(site, cancel)
	reply, _, _, err := dirs.Open(req)
	if err != nil {
		return err
	}
	defer func() {
		for _, d := range dirs.Dirs() {
			dirs.Close(d.Dir)
		}
	}()
	if pln != nil {
		go func() {
			if err := serve(ctx, pln, site.PreviewHandler()); err != nil {
				fmt.Fprintln(stderr, "gh-mini: HTML previews stopped:", err)
			}
		}()
	}

	base := "http://" + browserAddr(c.host, ln.Addr())
	url := base + reply.Path
	fmt.Fprintf(stdout, "gh-mini: serving %s at %s\n", reply.Dir, url)
	if ifaddrs, err := net.InterfaceAddrs(); err == nil {
		for _, addr := range lanAddrs(ln.Addr(), ifaddrs) {
			fmt.Fprintf(stdout, "gh-mini: also at http://%s%s\n", addr, reply.Path)
		}
	}
	if pln != nil {
		fmt.Fprintf(stdout, "gh-mini: HTML previews on port %d\n", sopts.PreviewPort)
	}

	handler := site.Handler()
	// Registered for other gh-mini to find, and for --list and --shutdown;
	// a gh-mini that cannot be still serves its directory
	logPath := ""
	if logged != nil {
		logPath = logged.path
	}
	if in, err := register(ln.Addr(), base, logPath); err != nil {
		fmt.Fprintln(stderr, "gh-mini: not found by other gh-mini nor listed:", err)
	} else {
		defer in.Unregister()
		mux := http.NewServeMux()
		mux.Handle(instance.Path, in.Handler(dirs, cancel))
		mux.Handle("/", handler)
		handler = mux
	}
	// Found by the others now, which may look
	unlock()

	if !c.noOpen {
		openBrowser(url, stderr)
	}
	if backgrounded {
		if logged != nil {
			fmt.Fprintf(tty, "gh-mini: its log is at %s\n", logged.path)
		}
		ready(tty, ttyErr)
		if logged != nil {
			logged.detach()
		}
	}
	err = serve(ctx, ln, handler)
	// ^C stops the server, and every directory it serves with it
	if others := otherDirs(dirs.Dirs(), reply.Dir); len(others) > 0 && !backgrounded {
		fmt.Fprintf(stderr, "gh-mini: stopped serving %s too\n", strings.Join(others, ", "))
	}
	return err
}

// otherDirs are the directories served but root.
func otherDirs(dirs []instance.Served, root string) []string {
	var out []string
	for _, d := range dirs {
		if d.Dir != root {
			out = append(out, d.Dir)
		}
	}
	return out
}

// serverFlags are the flags of the server, which a server running already
// keeps, and dirFlags those of a directory, which open it again when given.
var (
	serverFlags = []string{"host", "preview-port", "theme", "theme-dir"}
	dirFlags    = []string{"skip", "translations", "no-changes", "no-reload"}
)

// openIn opens the directory in the server running on the port, and stays
// in the foreground until ^C, serving it until then, unless --background.
// unlock lets others look for the server once the directory is opened.
func openIn(ctx context.Context, in *instance.Instance, c config, req instance.OpenRequest, unlock func(), stdout, stderr io.Writer) error {
	if in.Protocol != instance.Protocol {
		return fmt.Errorf("the gh-mini on port %d is of another version (%s): stop it with gh-mini --shutdown %d, then run gh-mini again", in.Port, cmp.Or(in.Version, "older"), in.Port)
	}
	// Opened in a server listening to other machines, a directory meant
	// for this one would be shown to them
	if loopbackHost(c.host) && !in.Loopback {
		return fmt.Errorf("the gh-mini on port %d listens to other machines too: serve this directory on another port with -p, or give --host to show it to them", in.Port)
	}
	for _, f := range c.explicitServer {
		if f == "host" && !loopbackHost(c.host) && !in.Loopback {
			continue
		}
		fmt.Fprintf(stderr, "gh-mini: --%s has no effect: the gh-mini on port %d keeps its own\n", f, in.Port)
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	o, err := in.Open(wait, req)
	if err != nil {
		return err
	}
	unlock()
	url := in.URL + o.Path
	fmt.Fprintf(stdout, "gh-mini: serving %s at %s, on the gh-mini on port %d\n", o.Dir, url, in.Port)
	if in.Log != "" {
		fmt.Fprintf(stdout, "gh-mini: its log is at %s\n", in.Log)
	}
	if !c.noOpen {
		openBrowser(url, stderr)
	}
	if req.Background {
		return nil
	}
	// Served until ^C, or until --shutdown takes it away or stops the
	// server
	sig, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	gone := make(chan struct{})
	go func() {
		o.Wait()
		close(gone)
	}()
	select {
	case <-sig.Done():
		o.Release()
	case <-gone:
		fmt.Fprintf(stderr, "gh-mini: %s is no longer served\n", o.Dir)
	}
	return nil
}

// onPort is the gh-mini serving on port, or nil.
func onPort(states string, port int) *instance.Instance {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	all, err := instance.List(ctx, states)
	if err != nil {
		return nil
	}
	for _, in := range all {
		if in.Port == port {
			return in
		}
	}
	return nil
}

// loopbackHost tells whether --host is this machine only.
func loopbackHost(host string) bool {
	if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") {
		return true
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

// register writes the file other gh-mini find the server by. It is
// reached at base, where the browser is sent.
func register(addr net.Addr, base, log string) (*instance.Instance, error) {
	dir, err := instance.Dir()
	if err != nil {
		return nil, err
	}
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return nil, fmt.Errorf("not a TCP address: %s", addr)
	}
	return instance.Register(dir, tcp.Port, base, version.String(), tcp.IP.IsLoopback(), log)
}

// list prints the directories the servers running serve, a port, the
// GitHub repository, if any, and a directory to a line. The directory, of
// any length, comes last, so that the others line up.
func list(stdout io.Writer) error {
	dir, err := instance.Dir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	all, err := instance.List(ctx, dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, in := range all {
		dirs, err := in.Dirs(ctx)
		if err != nil {
			errs = append(errs, fmt.Errorf("port %d: %w", in.Port, err))
			continue
		}
		for _, d := range dirs {
			fmt.Fprintf(stdout, "%d\t%s\t%s\n", in.Port, d.Repo, d.Dir)
		}
	}
	return errors.Join(errs...)
}

// stopTarget is what --shutdown is given: a port, which stops the server
// on it, a directory, which stops serving it, or both, as a line of --list
// gives them, which stops serving the directory on that port only.
type stopTarget struct {
	port int
	dir  string
}

func (t stopTarget) String() string {
	switch {
	case t.dir == "":
		return strconv.Itoa(t.port)
	case t.port == 0:
		return t.dir
	}
	return fmt.Sprintf("%s on port %d", t.dir, t.port)
}

// parseTarget reads an argument of --shutdown, a port or a directory.
func parseTarget(arg string) stopTarget {
	if port, err := strconv.Atoi(arg); err == nil {
		return stopTarget{port: port}
	}
	return stopTarget{dir: realPath(arg)}
}

// realPath is a directory as servers know it, its symlinks resolved.
func realPath(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return dir
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return real
	}
	return abs
}

// readTargets reads the lines of --list, for --shutdown given no
// arguments. A terminal is not read: one typing ports would give them as
// arguments.
func readTargets(f *os.File) ([]stopTarget, error) {
	if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
		return nil, errors.New("--shutdown needs a port or a directory, or lines of --list in stdin")
	}
	return targetsOf(f)
}

// targetsOf gives the port and the directory of each line of --list in r,
// tab-separated with the directory last, so that the directory keeps its
// spaces. A line of one word is a port or a directory.
func targetsOf(r io.Reader) ([]stopTarget, error) {
	var out []stopTarget
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if f := strings.SplitN(line, "\t", 3); len(f) == 3 {
			if port, err := strconv.Atoi(f[0]); err == nil && f[2] != "" {
				out = append(out, stopTarget{port: port, dir: f[2]})
				continue
			}
		}
		if f := strings.Fields(line); len(f) > 0 {
			out = append(out, parseTarget(f[0]))
		}
	}
	return out, sc.Err()
}

// shutdown stops the servers on the ports, and serving the directories, it
// is given. One not found is an error, after the others are stopped.
func shutdown(targets []stopTarget, stderr io.Writer) error {
	if len(targets) == 0 {
		return nil
	}
	dir, err := instance.Dir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	all, err := instance.List(ctx, dir)
	if err != nil {
		return err
	}
	stopped := map[int]bool{}
	var errs []error
	var missing []string
	for _, t := range targets {
		found := false
		for _, in := range all {
			if t.port != 0 && in.Port != t.port {
				continue
			}
			if stopped[in.Port] {
				// Named twice, by its port and a directory of it
				found = found || t.port != 0
				continue
			}
			if t.dir == "" {
				found = true
				if err := in.Shutdown(ctx); err != nil {
					errs = append(errs, err)
					continue
				}
				stopped[in.Port] = true
				fmt.Fprintf(stderr, "gh-mini: stopped the gh-mini on port %d\n", in.Port)
				continue
			}
			switch err := in.CloseDir(ctx, t.dir); {
			case errors.Is(err, instance.ErrNotServed):
			case err != nil:
				found = true
				errs = append(errs, fmt.Errorf("port %d: %w", in.Port, err))
			default:
				found = true
				fmt.Fprintf(stderr, "gh-mini: stopped serving %s on port %d\n", t.dir, in.Port)
			}
		}
		if !found {
			missing = append(missing, t.String())
		}
	}
	if len(missing) > 0 {
		errs = append(errs, fmt.Errorf("no gh-mini on or serving %s", strings.Join(missing, ", ")))
	}
	return errors.Join(errs...)
}

// serve serves h on ln until ctx is done, then lets the requests being
// answered finish. A page's event stream would never finish, so the
// requests' context is done too.
func serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	hs := &http.Server{
		Handler: h,
		// A client sending its headers slowly, or keeping a connection
		// idle, must not hold the server's connections for good, as on a
		// LAN with --host 0.0.0.0
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return base },
	}
	done := make(chan error, 1)
	go func() { done <- hs.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	cancel()
	shutdown, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	return hs.Shutdown(shutdown)
}

// resolve returns the directory to serve and the URL path to open.
func resolve(arg string) (string, string, error) {
	if arg == "" {
		arg = "."
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return "", "", err
	}
	// Watch events and paths under the root must agree, so resolve /tmp
	// and other symlinks once here
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", "", err
	}
	if info.IsDir() {
		return abs, "/", nil
	}
	root := filepath.Dir(abs)
	if cwd, err := os.Getwd(); err == nil {
		if cwd, err = filepath.EvalSymlinks(cwd); err == nil && !tooWide(cwd) {
			if rel, err := filepath.Rel(cwd, abs); err == nil && !strings.HasPrefix(rel, "..") {
				root = cwd
			}
		}
	}
	rel, _ := filepath.Rel(root, abs)
	return root, "/" + filepath.ToSlash(rel), nil
}

// openBrowser opens url in the browser. One that cannot be started is told
// to stderr and is no reason to stop: the URL is on the terminal already.
func openBrowser(url string, stderr io.Writer) {
	args, err := browserCommand(os.Getenv("BROWSER"), runtime.GOOS)
	if err == nil {
		args = append(args, url)
		err = exec.Command(args[0], args[1:]...).Start()
	}
	if err != nil {
		fmt.Fprintln(stderr, "gh-mini: the browser was not opened:", err)
	}
}

// browserCommand is the command, with its arguments, that opens a URL given
// after them: the one in $BROWSER, split into words as a shell and gh do,
// or, when it holds none, the system's.
func browserCommand(browser, goos string) ([]string, error) {
	args, err := shlex.Split(browser)
	if err != nil {
		return nil, fmt.Errorf("$BROWSER: %w", err)
	}
	if len(args) > 0 {
		return args, nil
	}
	switch goos {
	case "darwin":
		return []string{"open"}, nil
	case "windows":
		return []string{"explorer"}, nil
	}
	return []string{"xdg-open"}, nil
}

func defaultThemesDir() string {
	dir := os.Getenv("XDG_CONFIG_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		dir = filepath.Join(home, ".config")
	}
	return filepath.Join(dir, "gh-mini", "themes")
}

func splitList(s string) []string {
	var out []string
	for f := range strings.SplitSeq(s, ",") {
		if f = strings.TrimSpace(f); f != "" {
			out = append(out, f)
		}
	}
	return out
}

// browserAddr is the address a browser opens for a listener on host. A
// name, as localhost, is kept: the listener has only the address it
// resolved to, and the page's settings cookie belongs to the name. One on
// every address, as with --host 0.0.0.0, is reached as localhost: browsers
// refuse to open 0.0.0.0 or [::].
func browserAddr(host string, a net.Addr) string {
	tcp, ok := a.(*net.TCPAddr)
	if !ok {
		return a.String()
	}
	port := strconv.Itoa(tcp.Port)
	switch {
	case tcp.IP == nil || tcp.IP.IsUnspecified():
		return net.JoinHostPort("localhost", port)
	case net.ParseIP(host) == nil:
		return net.JoinHostPort(host, port)
	}
	return a.String()
}

// lanAddrs gives the addresses other machines can reach the server at, if
// it listens on all of them: the IPv4 addresses of the machine's
// interfaces, but not loopback or link-local ones.
func lanAddrs(a net.Addr, ifaddrs []net.Addr) []string {
	tcp, ok := a.(*net.TCPAddr)
	if !ok || tcp.IP == nil || !tcp.IP.IsUnspecified() {
		return nil
	}
	var out []string
	for _, ia := range ifaddrs {
		n, ok := ia.(*net.IPNet)
		if !ok || n.IP.To4() == nil || n.IP.IsLoopback() || n.IP.IsLinkLocalUnicast() {
			continue
		}
		out = append(out, net.JoinHostPort(n.IP.String(), strconv.Itoa(tcp.Port)))
	}
	return out
}

// hostNames are the names the server answers to besides localhost and IP
// addresses: the one given to --host, and when it listens on every
// address, the machine's own, as other machines reach it by.
func hostNames(host string, a net.Addr) []string {
	var out []string
	if host != "" && net.ParseIP(strings.Trim(host, "[]")) == nil {
		out = append(out, host)
	}
	if tcp, ok := a.(*net.TCPAddr); ok && (tcp.IP == nil || tcp.IP.IsUnspecified()) {
		if name, err := os.Hostname(); err == nil && name != "" {
			out = append(out, name)
			if !strings.Contains(name, ".") {
				out = append(out, name+".local")
			}
		}
	}
	return out
}

// tooWide tells a current directory too wide to serve for a file in it:
// the home directory or /, which a file there does not mean to walk.
func tooWide(dir string) bool {
	if dir == string(filepath.Separator) {
		return true
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	if real, err := filepath.EvalSymlinks(home); err == nil {
		home = real
	}
	return dir == home
}
