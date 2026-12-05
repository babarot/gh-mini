// Command gh-mini serves a directory as a small, local GitHub.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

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

With --background, it returns once serving, and keeps serving until
--shutdown stops it.

With a FILE, the current directory is served when it holds the file,
unless it is your home directory or /, and the file is opened.

A directory a gh-mini serves already is opened there, not served again.

--list prints the gh-mini servers running, a port, the GitHub repository
of its origin, if any, and a directory to a line. --shutdown stops those on the ports or serving the directories given,
or, given none, those on the lines of --list read from stdin, so that one
can be picked to stop:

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
	fs.IntVar(&c.port, "port", 6419, "port to listen on; the next free one is used when it is taken")
	fs.StringVar(&c.host, "host", "localhost", "address to listen on")
	fs.IntVar(&c.previewPort, "preview-port", 0, "port for HTML previews; 0 picks a free one")
	fs.BoolVar(&c.noOpen, "no-open", false, "do not open the browser")
	fs.BoolVar(&c.background, "b", false, "")
	fs.BoolVar(&c.background, "background", false, "return once serving, and keep serving until --shutdown")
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
	fs.BoolVar(&c.list, "list", false, "print the gh-mini servers running: port, GitHub repository and directory")
	fs.BoolVar(&c.shutdown, "shutdown", false, "stop the gh-mini servers on the ports or serving the directories given, or on the lines of --list in stdin")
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
		stop := c.stop
		if len(stop) == 0 {
			if stop, err = readPorts(os.Stdin); err != nil {
				return err
			}
		}
		return shutdown(stop, stderr)
	}
	root, open, err := resolve(c.target)
	if err != nil {
		return err
	}
	// One gh-mini to a directory: one serving it already is opened, with
	// the flags it was started with
	if in, open := serving(root, open); in != nil {
		url := in.URL + server.DirPrefix(in.Dir) + open
		fmt.Fprintf(stdout, "gh-mini: already serving %s at %s\n", in.Dir, url)
		if !c.noOpen {
			openBrowser(url)
		}
		return nil
	}
	// Started again only to serve: what is wrong with the target, and a
	// gh-mini serving it already, are told by the one started first
	ready, backgrounded := backgrounded()
	if c.background && !backgrounded {
		return background(args, stdout, stderr)
	}

	ln, err := listen(c.host, c.port)
	if err != nil {
		return err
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
	dopts := server.DirOptions{
		Root:         root,
		Name:         filepath.Base(root),
		Skip:         c.skip,
		Translations: c.translations,
		Reload:       !c.noReload,
		NoChanges:    c.noChanges,
	}
	if pln != nil {
		addr, _ := pln.Addr().(*net.TCPAddr)
		sopts.PreviewPort = addr.Port
	}
	site := server.NewSite(sopts)
	srv, err := site.Open(dopts)
	if err != nil {
		return err
	}
	defer srv.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if pln != nil {
		go func() {
			if err := serve(ctx, pln, site.PreviewHandler()); err != nil {
				fmt.Fprintln(stderr, "gh-mini: HTML previews stopped:", err)
			}
		}()
	}

	base := "http://" + browserAddr(c.host, ln.Addr())
	url := base + srv.Base() + open
	fmt.Fprintf(stdout, "gh-mini: serving %s at %s\n", root, url)
	if ifaddrs, err := net.InterfaceAddrs(); err == nil {
		for _, addr := range lanAddrs(ln.Addr(), ifaddrs) {
			fmt.Fprintf(stdout, "gh-mini: also at http://%s%s%s\n", addr, srv.Base(), open)
		}
	}
	if pln != nil {
		fmt.Fprintf(stdout, "gh-mini: HTML previews on port %d\n", sopts.PreviewPort)
	}

	handler := site.Handler()
	// Registered for --list and --shutdown; a gh-mini that cannot be is
	// still a gh-mini
	if in, err := register(root, srv.Repo(), ln.Addr(), base); err != nil {
		fmt.Fprintln(stderr, "gh-mini: not listed for --list:", err)
	} else {
		defer in.Unregister()
		mux := http.NewServeMux()
		mux.Handle(instance.Path, in.Handler(cancel))
		mux.Handle("/", handler)
		handler = mux
	}

	if !c.noOpen {
		openBrowser(url)
	}
	if backgrounded {
		ready(stdout, stderr)
	}
	return serve(ctx, ln, handler)
}

// register writes the file --list finds the server by. It is reached at
// base, where the browser is sent.
func register(root, repo string, addr net.Addr, base string) (*instance.Instance, error) {
	dir, err := instance.Dir()
	if err != nil {
		return nil, err
	}
	tcp, ok := addr.(*net.TCPAddr)
	if !ok {
		return nil, fmt.Errorf("not a TCP address: %s", addr)
	}
	return instance.Register(dir, tcp.Port, root, repo, base)
}

// serving gives the gh-mini to open root and open, the URL path resolve
// gives, at, and the path there: one serving root, or for a file, the
// one serving the closest directory above it. It gives nil when there is
// none or the servers cannot be told.
func serving(root, open string) (*instance.Instance, string) {
	dir, err := instance.Dir()
	if err != nil {
		return nil, ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	all, err := instance.List(ctx, dir)
	if err != nil {
		return nil, ""
	}
	if open == "/" {
		for _, in := range all {
			if in.Dir == root {
				return in, open
			}
		}
		return nil, ""
	}
	// A file is shown by any gh-mini serving a directory above it; which
	// directory resolve took is only where one would be started
	file := filepath.Join(root, filepath.FromSlash(open))
	var found *instance.Instance
	var path string
	for _, in := range all {
		rel, err := filepath.Rel(in.Dir, file)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if found == nil || len(in.Dir) > len(found.Dir) {
			found, path = in, "/"+filepath.ToSlash(rel)
		}
	}
	return found, path
}

// list prints the servers running, a port, the GitHub repository, if any,
// and a directory to a line. The directory, of any length, comes last, so
// that the others line up.
func list(stdout io.Writer) error {
	dir, err := instance.Dir()
	if err != nil {
		return err
	}
	all, err := instance.List(context.Background(), dir)
	if err != nil {
		return err
	}
	for _, in := range all {
		fmt.Fprintf(stdout, "%d\t%s\t%s\n", in.Port, in.Repo, in.Dir)
	}
	return nil
}

// readPorts reads the ports off lines of --list, for --shutdown given no
// arguments. A terminal is not read: one typing ports would give them as
// arguments.
func readPorts(f *os.File) ([]string, error) {
	if info, err := f.Stat(); err == nil && info.Mode()&os.ModeCharDevice != 0 {
		return nil, errors.New("--shutdown needs a port or a directory, or lines of --list in stdin")
	}
	return portsOf(f)
}

// portsOf gives the first field of each line of r that has one, the port
// in a line of --list.
func portsOf(r io.Reader) ([]string, error) {
	var out []string
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) > 0 {
			out = append(out, f[0])
		}
	}
	return out, sc.Err()
}

// shutdown stops the servers on the ports or serving the directories in
// args. A server named twice, by its port and its directory as a line of
// --list gives them, is stopped once. An argument naming none is an error,
// after the others are stopped.
func shutdown(args []string, stderr io.Writer) error {
	dir, err := instance.Dir()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if len(args) == 0 {
		return nil
	}
	all, err := instance.List(ctx, dir)
	if err != nil {
		return err
	}
	stop := map[*instance.Instance]bool{}
	var missing []string
	for _, arg := range args {
		found := false
		for _, in := range all {
			if matches(in, arg) {
				stop[in] = true
				found = true
			}
		}
		if !found {
			missing = append(missing, arg)
		}
	}
	var errs []error
	for _, in := range all {
		if !stop[in] {
			continue
		}
		if err := in.Shutdown(ctx); err != nil {
			errs = append(errs, err)
			continue
		}
		fmt.Fprintf(stderr, "gh-mini: stopped %d %s\n", in.Port, in.Dir)
	}
	if len(missing) > 0 {
		errs = append(errs, fmt.Errorf("no gh-mini on or serving %s", strings.Join(missing, ", ")))
	}
	return errors.Join(errs...)
}

// matches tells whether arg names the server: its port, or the directory
// it serves.
func matches(in *instance.Instance, arg string) bool {
	if port, err := strconv.Atoi(arg); err == nil {
		return in.Port == port
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return false
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	return in.Dir == abs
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

func listen(host string, port int) (net.Listener, error) {
	var last error
	for p := port; p < port+20; p++ {
		ln, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprint(p)))
		if err == nil {
			return ln, nil
		}
		last = err
	}
	return nil, last
}

func openBrowser(url string) {
	var cmd string
	switch runtime.GOOS {
	case "darwin":
		cmd = "open"
	case "windows":
		cmd = "explorer"
	default:
		cmd = "xdg-open"
	}
	_ = exec.Command(cmd, url).Start()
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
