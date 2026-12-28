package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/babarot/gh-mini/internal/instance"
	"github.com/babarot/gh-mini/internal/server"
	"github.com/babarot/gh-mini/internal/version"
)

// A gh-mini started by --background is this test binary run again: it
// serves as gh-mini does.
func TestMain(m *testing.M) {
	if _, ok := os.LookupEnv(backgroundEnv); ok {
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestSplitList(t *testing.T) {
	for s, want := range map[string][]string{
		"":                            nil,
		".git":                        {".git"},
		".git,node_modules,.DS_Store": {".git", "node_modules", ".DS_Store"},
		" .git , node_modules ,":      {".git", "node_modules"},
		",,":                          nil,
		"dir with space,x":            {"dir with space", "x"},
	} {
		if got := splitList(s); !slices.Equal(got, want) {
			t.Errorf("splitList(%q) = %q, want %q", s, got, want)
		}
	}
}

func TestDefaultThemesDir(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	if got, want := defaultThemesDir(), filepath.Join("/xdg", "gh-mini", "themes"); got != want {
		t.Errorf("with XDG_CONFIG_HOME: got %q, want %q", got, want)
	}
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("HOME", home)
	if got, want := defaultThemesDir(), filepath.Join(home, ".config", "gh-mini", "themes"); got != want {
		t.Errorf("without XDG_CONFIG_HOME: got %q, want %q", got, want)
	}
}

// mkdirs makes a directory holding a/b/c.md and d.md, and returns its path
// with symlinks resolved, as resolve returns paths.
func mkdirs(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a/b/c.md", "d.md"} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestResolve(t *testing.T) {
	dir := mkdirs(t)
	other := mkdirs(t)
	t.Chdir(dir)
	for _, tt := range []struct {
		arg, root, open string
	}{
		// A directory is served itself
		{"", dir, "/"},
		{".", dir, "/"},
		{"a", filepath.Join(dir, "a"), "/"},
		{filepath.Join(other, "a"), filepath.Join(other, "a"), "/"},
		// A file under the current directory: the current directory is
		// served, so the files around it are in the tree
		{"d.md", dir, "/d.md"},
		{"a/b/c.md", dir, "/a/b/c.md"},
		{filepath.Join(dir, "a/b/c.md"), dir, "/a/b/c.md"},
		// A file elsewhere: its own directory is served
		{filepath.Join(other, "a/b/c.md"), filepath.Join(other, "a/b"), "/c.md"},
	} {
		root, open, err := resolve(tt.arg)
		if err != nil {
			t.Errorf("resolve(%q): %v", tt.arg, err)
			continue
		}
		if root != tt.root || open != tt.open {
			t.Errorf("resolve(%q) = %q, %q, want %q, %q", tt.arg, root, open, tt.root, tt.open)
		}
	}
	if _, _, err := resolve("nope"); err == nil {
		t.Error("resolve(nope): no error")
	}
}

// From inside a subdirectory, a file above it is served from its own
// directory, not from the current one.
func TestResolveFileAboveCwd(t *testing.T) {
	dir := mkdirs(t)
	t.Chdir(filepath.Join(dir, "a"))
	root, open, err := resolve("../d.md")
	if err != nil {
		t.Fatal(err)
	}
	if root != dir || open != "/d.md" {
		t.Errorf("got %q, %q, want %q, /d.md", root, open, dir)
	}
}

// Paths are resolved through symlinks, so that they agree with the
// watcher's events.
func TestResolveSymlink(t *testing.T) {
	dir := mkdirs(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	root, open, err := resolve(link)
	if err != nil {
		t.Fatal(err)
	}
	if root != dir || open != "/" {
		t.Errorf("got %q, %q, want %q, /", root, open, dir)
	}
}

func TestParseArgsDefaults(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	t.Setenv("GH_MINI_THEME", "")
	c, err := parseArgs(nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := config{
		port:      6419,
		host:      "localhost",
		skip:      []string{".git", "node_modules", ".DS_Store"},
		themesDir: filepath.Join("/xdg", "gh-mini", "themes"),
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got %+v, want %+v", c, want)
	}
}

func TestParseArgs(t *testing.T) {
	t.Setenv("GH_MINI_THEME", "sepia")
	c, err := parseArgs([]string{
		"-p", "8000", "--host", "0.0.0.0", "--no-open", "--no-reload",
		"--skip", "dist, .cache", "--theme-dir", "/t", "docs",
	}, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	want := config{
		port:      8000,
		host:      "0.0.0.0",
		noOpen:    true,
		noReload:  true,
		theme:     "sepia",
		skip:      []string{"dist", ".cache"},
		themesDir: "/t",
		target:    "docs",
		// Given, as $GH_MINI_THEME is not
		explicitServer: []string{"host", "theme-dir"},
		explicitDir:    true,
	}
	if !reflect.DeepEqual(c, want) {
		t.Errorf("got %+v, want %+v", c, want)
	}

	// --port is the long form of -p, and --theme wins over $GH_MINI_THEME
	if c, _ := parseArgs([]string{"--port=9000", "--theme=dark"}, io.Discard); c.port != 9000 || c.theme != "dark" {
		t.Errorf("--port=9000 --theme=dark: got port %d, theme %q", c.port, c.theme)
	}
	// An empty --skip leaves nothing out
	if c, _ := parseArgs([]string{"--skip="}, io.Discard); c.skip != nil {
		t.Errorf("--skip=: got %q", c.skip)
	}
}

func TestParseArgsHelp(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	var stderr strings.Builder
	if _, err := parseArgs([]string{"-h"}, &stderr); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("err = %v, want flag.ErrHelp", err)
	}
	out := stderr.String()
	for _, s := range []string{
		"Usage:\n  gh-mini [flags] [DIR | FILE]",
		"Themes are CSS files in " + filepath.Join("/xdg", "gh-mini", "themes") + ".",
		`  -p, --port         port of the gh-mini to serve the directory, started on it when there is none; 0 starts one on a free port (default "6419")`,
		"  --no-open          do not open the browser\n",
		`  --skip             comma-separated names left out of the tree (default ".git,node_modules,.DS_Store")`,
	} {
		if !strings.Contains(out, s) {
			t.Errorf("usage does not contain %q:\n%s", s, out)
		}
	}
	// -p and -b are listed only as part of --port and --background
	for _, s := range []string{"  --p ", "  --b "} {
		if strings.Contains(out, s) {
			t.Errorf("usage lists %q on its own:\n%s", s, out)
		}
	}
	if !strings.Contains(out, "  -b, --background   return once serving") {
		t.Errorf("usage does not list -b, --background:\n%s", out)
	}
}

func TestParseArgsErrors(t *testing.T) {
	var stderr strings.Builder
	_, err := parseArgs([]string{"--bogus"}, &stderr)
	var ue usageError
	if !errors.As(err, &ue) {
		t.Errorf("--bogus: err = %v, want a usageError", err)
	}
	if !strings.Contains(stderr.String(), "flag provided but not defined: -bogus") {
		t.Errorf("--bogus: stderr does not tell what is wrong:\n%s", stderr.String())
	}

	stderr.Reset()
	_, err = parseArgs([]string{"a", "b"}, &stderr)
	if err == nil || err.Error() != "too many arguments" || errors.As(err, &ue) {
		t.Errorf("a b: err = %v, want too many arguments", err)
	}
	if !strings.Contains(stderr.String(), "Usage:") {
		t.Errorf("a b: usage is not shown:\n%s", stderr.String())
	}

	if _, err := parseArgs([]string{"-p", "x"}, io.Discard); !errors.As(err, &ue) {
		t.Errorf("-p x: err = %v, want a usageError", err)
	}

	stderr.Reset()
	if _, err := parseArgs([]string{"--translations", "{name}"}, &stderr); !errors.As(err, &ue) {
		t.Errorf("--translations {name}: err = %v, want a usageError", err)
	}
	if !strings.Contains(stderr.String(), "needs {name} and {lang} once each") {
		t.Errorf("--translations {name}: stderr does not tell what is wrong:\n%s", stderr.String())
	}
}

func TestParseArgsTranslations(t *testing.T) {
	t.Setenv("GH_MINI_TRANSLATIONS", "dir")
	if c, err := parseArgs(nil, io.Discard); err != nil || c.translations != "dir" {
		t.Errorf("from the environment: got %q, %v", c.translations, err)
	}
	if c, err := parseArgs([]string{"--translations", "{name}_{lang}"}, io.Discard); err != nil || c.translations != "{name}_{lang}" {
		t.Errorf("--translations over the environment: got %q, %v", c.translations, err)
	}
	t.Setenv("GH_MINI_TRANSLATIONS", "off,dir")
	var ue usageError
	if _, err := parseArgs(nil, io.Discard); err == nil || errors.As(err, &ue) || !strings.Contains(err.Error(), "$GH_MINI_TRANSLATIONS") {
		t.Errorf("a wrong $GH_MINI_TRANSLATIONS: err = %v", err)
	}
	if _, err := parseArgs([]string{"--translations", "suffix"}, io.Discard); err != nil {
		t.Errorf("--translations over a wrong $GH_MINI_TRANSLATIONS: %v", err)
	}
}

func TestRunVersion(t *testing.T) {
	var stdout strings.Builder
	if err := run([]string{"--version"}, &stdout, io.Discard); err != nil {
		t.Fatal(err)
	}
	if got, want := stdout.String(), "gh-mini "+version.String()+"\n"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRunHelp(t *testing.T) {
	if err := run([]string{"-h"}, io.Discard, io.Discard); err != nil {
		t.Errorf("-h: %v", err)
	}
}

func TestRunMissingTarget(t *testing.T) {
	err := run([]string{filepath.Join(t.TempDir(), "nope")}, io.Discard, io.Discard)
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v, want one for a missing file", err)
	}
}

func TestBrowserAddr(t *testing.T) {
	for _, tt := range []struct{ host, addr, want string }{
		{"localhost", "127.0.0.1:6419", "localhost:6419"},
		{"localhost", "[::1]:6419", "localhost:6419"},
		{"mini.test", "127.0.0.1:6419", "mini.test:6419"},
		{"127.0.0.1", "127.0.0.1:6419", "127.0.0.1:6419"},
		{"::1", "[::1]:6419", "[::1]:6419"},
		{"0.0.0.0", "0.0.0.0:6419", "localhost:6419"},
		{"::", "[::]:6419", "localhost:6419"},
		{"", "[::]:6419", "localhost:6419"},
	} {
		a, err := net.ResolveTCPAddr("tcp", tt.addr)
		if err != nil {
			t.Fatal(err)
		}
		if got := browserAddr(tt.host, a); got != tt.want {
			t.Errorf("browserAddr(%q, %s) = %s, want %s", tt.host, tt.addr, got, tt.want)
		}
	}
}

func TestLanAddrs(t *testing.T) {
	var ifaddrs []net.Addr
	for _, cidr := range []string{"127.0.0.1/8", "192.168.1.5/24", "169.254.3.4/16", "::1/128", "fe80::1/64", "2001:db8::5/64", "10.0.0.7/8"} {
		ip, n, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatal(err)
		}
		n.IP = ip
		ifaddrs = append(ifaddrs, n)
	}
	for addr, want := range map[string]string{
		"0.0.0.0:6419":   "192.168.1.5:6419 10.0.0.7:6419",
		"[::]:6419":      "192.168.1.5:6419 10.0.0.7:6419",
		"127.0.0.1:6419": "",
		"[::1]:6419":     "",
		"10.0.0.7:6419":  "",
	} {
		a, err := net.ResolveTCPAddr("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(lanAddrs(a, ifaddrs), " "); got != want {
			t.Errorf("lanAddrs(%s) = %q, want %q", addr, got, want)
		}
	}
}

func TestHostNames(t *testing.T) {
	name, err := os.Hostname()
	if err != nil {
		t.Skip(err)
	}
	machine := name
	if !strings.Contains(name, ".") {
		machine += " " + name + ".local"
	}
	for _, tt := range []struct{ host, addr, want string }{
		{"localhost", "127.0.0.1:6419", "localhost"},
		{"127.0.0.1", "127.0.0.1:6419", ""},
		{"::1", "[::1]:6419", ""},
		{"box.local", "192.168.1.5:6419", "box.local"},
		{"0.0.0.0", "0.0.0.0:6419", machine},
		{"", "[::]:6419", machine},
	} {
		a, err := net.ResolveTCPAddr("tcp", tt.addr)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(hostNames(tt.host, a), " "); got != tt.want {
			t.Errorf("hostNames(%q, %s) = %q, want %q", tt.host, tt.addr, got, tt.want)
		}
	}
}

// From the home directory, a file is served with its own directory, not
// the whole home.
func TestResolveFromHome(t *testing.T) {
	home := mkdirs(t)
	t.Setenv("HOME", home)
	t.Chdir(home)
	root, open, err := resolve("a/b/c.md")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "a", "b"); root != want || open != "/c.md" {
		t.Errorf("got %q, %q, want %q, /c.md", root, open, want)
	}
}

// On an interrupt the server stops at once, an open event stream and all.
func TestServeStops(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	streaming := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(streaming)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, ln, h) }()
	resp, err := http.Get("http://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	<-streaming
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("serve: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("serve waits on the stream")
	}
}

func TestParseArgsListShutdown(t *testing.T) {
	if c, err := parseArgs([]string{"--list"}, io.Discard); err != nil || !c.list {
		t.Errorf("--list: got %+v, %v", c, err)
	}
	if c, err := parseArgs([]string{"--shutdown", "6419", "docs"}, io.Discard); err != nil || !c.shutdown || !slices.Equal(c.stop, []string{"6419", "docs"}) || c.target != "" {
		t.Errorf("--shutdown 6419 docs: got %+v, %v", c, err)
	}
	if c, err := parseArgs([]string{"--shutdown"}, io.Discard); err != nil || !c.shutdown || len(c.stop) != 0 {
		t.Errorf("--shutdown: got %+v, %v", c, err)
	}
	for _, args := range [][]string{{"--list", "docs"}, {"--list", "--shutdown"}} {
		if _, err := parseArgs(args, io.Discard); err == nil {
			t.Errorf("%q: no error", args)
		}
	}
}

func TestParseArgsBackground(t *testing.T) {
	for _, arg := range []string{"-b", "--background"} {
		if c, err := parseArgs([]string{arg}, io.Discard); err != nil || !c.background {
			t.Errorf("%s: got %+v, %v", arg, c, err)
		}
	}
}

// --background returns once the gh-mini it starts serves, which keeps
// serving until --shutdown stops it.
func TestRunBackground(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := mkdirs(t)
	var stdout, stderr strings.Builder
	done := make(chan error, 1)
	go func() {
		done <- run([]string{"-b", "--no-open", "--host", "127.0.0.1", "-p", "0", "--preview-port", "0", "--theme", "nope", root}, &stdout, &stderr)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("run: %v\n%s", err, stderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("--background did not return")
	}
	if !strings.Contains(stdout.String(), "gh-mini: serving "+root+" at http://127.0.0.1:") {
		t.Errorf("stdout does not tell where it serves:\n%s", stdout.String())
	}
	var out strings.Builder
	if err := list(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "\t"+root+"\n") {
		t.Fatalf("--list does not show it:\n%s", out.String())
	}
	resp, err := http.Get(strings.TrimSpace(strings.SplitN(strings.SplitN(stdout.String(), " at ", 2)[1], "\n", 2)[0]))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("GET: %s", resp.Status)
	}

	// What it tells goes to its log too, each line with its time, and a
	// gh-mini opening another directory in it tells where the log is
	_, path, ok := strings.Cut(stdout.String(), "gh-mini: its log is at ")
	if !ok {
		t.Fatalf("stdout does not tell where the log is:\n%s", stdout.String())
	}
	path, _, _ = strings.Cut(path, "\n")
	if want := filepath.Join(os.Getenv("XDG_STATE_HOME"), "gh-mini", "logs"); filepath.Dir(path) != want {
		t.Errorf("log %s, want one in %s", path, want)
	}
	logged, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	stamped := regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d gh-mini: `)
	for _, want := range []string{`no theme "nope"`, "serving " + root} {
		if !strings.Contains(string(logged), want) {
			t.Errorf("the log does not tell %q:\n%s", want, logged)
		}
	}
	if n := strings.Count(string(logged), "\n"); len(stamped.FindAllString(string(logged), -1)) != n {
		t.Errorf("not every line of the log begins with its time:\n%s", logged)
	}
	port := regexp.MustCompile(`127\.0\.0\.1:(\d+)`).FindStringSubmatch(stdout.String())[1]
	other := t.TempDir()
	var again strings.Builder
	if err := run([]string{"-b", "--no-open", "-p", port, other}, &again, io.Discard); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(again.String(), "gh-mini: its log is at "+path+"\n") {
		t.Errorf("opening another directory does not tell where the log is:\n%s", again.String())
	}
	if err := shutdown([]stopTarget{parseTarget(port)}, io.Discard); err != nil {
		t.Fatal(err)
	}
}

// Once the gh-mini that started it has returned, the log alone is
// written to; each line begins with its time, a line written in parts too.
func TestLogFile(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	l, err := openLog(6419)
	if err != nil {
		t.Fatal(err)
	}
	var tty strings.Builder
	w := l.writer(&tty)
	fmt.Fprint(w, "one\ntw")
	fmt.Fprint(w, "o\n")
	l.detach()
	fmt.Fprint(w, "three\n")
	l.Close()
	if tty.String() != "one\ntwo\n" {
		t.Errorf("the terminal got %q", tty.String())
	}
	b, err := os.ReadFile(l.path)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d (one|two|three)\n){3}$`).Match(b) {
		t.Errorf("the log is %q", b)
	}
	// A gh-mini started again on the port begins it anew
	if l, err = openLog(6419); err != nil {
		t.Fatal(err)
	}
	l.Close()
	if b, _ := os.ReadFile(l.path); len(b) != 0 {
		t.Errorf("the log kept %q", b)
	}
}

// A missing target is told before starting another gh-mini.
func TestRunBackgroundMissingTarget(t *testing.T) {
	err := run([]string{"-b", "--no-open", filepath.Join(t.TempDir(), "nope")}, io.Discard, io.Discard)
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("err = %v, want one for a missing file", err)
	}
}

// A gh-mini that cannot start tells why, and --background exits with its
// status.
func TestRunBackgroundFails(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	var stderr strings.Builder
	err := run([]string{"-b", "--no-open", "--host", "256.0.0.1", t.TempDir()}, io.Discard, &stderr)
	if code, ok := errors.AsType[exitCode](err); !ok || code != 1 {
		t.Errorf("err = %v, want exit status 1", err)
	}
	if !strings.Contains(stderr.String(), "gh-mini: listen tcp") {
		t.Errorf("stderr does not tell why:\n%s", stderr.String())
	}
}

func TestBrowserCommand(t *testing.T) {
	for _, tt := range []struct {
		browser, goos string
		want          []string
	}{
		{"", "darwin", []string{"open"}},
		{"", "windows", []string{"explorer"}},
		{"", "linux", []string{"xdg-open"}},
		{"  ", "linux", []string{"xdg-open"}},
		{"rex-open", "darwin", []string{"rex-open"}},
		{"open -a 'Google Chrome'", "darwin", []string{"open", "-a", "Google Chrome"}},
	} {
		if got, err := browserCommand(tt.browser, tt.goos); err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("%q on %s: got %q, %v, want %q", tt.browser, tt.goos, got, err, tt.want)
		}
	}
	if got, err := browserCommand("open -a 'Google", "darwin"); err == nil {
		t.Errorf("a quote left open: got %q, want an error", got)
	}
}

// fakeBrowser sets $BROWSER to a script writing its arguments to a file, a
// line for each time it is run, and returns the file.
func fakeBrowser(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the browser is a shell script")
	}
	dir := filepath.Join(t.TempDir(), "with space")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "browser")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"$*\" >>\"$0.out\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BROWSER", "'"+script+"' --new")
	return script + ".out"
}

// waitOpened waits until the fake browser has been given want.
func waitOpened(t *testing.T, file, want string) {
	t.Helper()
	var got []byte
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if got, _ = os.ReadFile(file); string(got) == want {
			return
		}
	}
	t.Fatalf("the browser was given %q, want %q", got, want)
}

// $BROWSER opens the page of a gh-mini starting the server and of one
// opening its directory there, but not with --no-open.
func TestRunBrowser(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	file := fakeBrowser(t)
	port := freePort(t)
	first := startRun(t, "--no-open=false", "--host", "127.0.0.1", "-p", port, mkdirs(t))
	waitOut(t, first.stdout, "gh-mini: serving ")
	want := "--new " + urlOf(t, first.stdout.String()) + "\n"
	waitOpened(t, file, want)

	unopened := startRun(t, "-p", port, t.TempDir())
	waitOut(t, unopened.stdout, ", on the gh-mini on port "+port)

	second := startRun(t, "--no-open=false", "-p", port, t.TempDir())
	waitOut(t, second.stdout, ", on the gh-mini on port "+port)
	waitOpened(t, file, want+"--new "+urlOf(t, second.stdout.String())+"\n")
}

func TestRunBackgroundBrowser(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	file := fakeBrowser(t)
	port := freePort(t)
	var stdout, stderr strings.Builder
	if err := run([]string{"-b", "--host", "127.0.0.1", "-p", port, "--preview-port", "0", mkdirs(t)}, &stdout, &stderr); err != nil {
		t.Fatalf("run: %v\n%s", err, stderr.String())
	}
	t.Cleanup(func() {
		if err := shutdown([]stopTarget{parseTarget(port)}, io.Discard); err != nil {
			t.Error(err)
		}
	})
	want := "--new " + urlOf(t, stdout.String()) + "\n"
	waitOpened(t, file, want)

	var again strings.Builder
	if err := run([]string{"-b", "-p", port, t.TempDir()}, &again, io.Discard); err != nil {
		t.Fatal(err)
	}
	waitOpened(t, file, want+"--new "+urlOf(t, again.String())+"\n")
}

// A browser that cannot be started is told, and the directory served.
func TestRunBrowserFails(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("BROWSER", filepath.Join(t.TempDir(), "nope"))
	s := startRun(t, "--no-open=false", "--host", "127.0.0.1", "-p", "0", mkdirs(t))
	waitOut(t, s.stderr, "gh-mini: the browser was not opened: ")
	if code := status(t, urlOf(t, s.stdout.String())); code != http.StatusOK {
		t.Errorf("GET: %d", code)
	}
}

func TestTargetsOf(t *testing.T) {
	got, err := targetsOf(strings.NewReader("6419\towner/name\t/a/dir with space\n\n6420\t\t/b\n  6421\n"))
	want := []stopTarget{{port: 6419, dir: "/a/dir with space"}, {port: 6420, dir: "/b"}, {port: 6421}}
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("got %+v, %v", got, err)
	}
}

func TestLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{"localhost": true, "127.0.0.1": true, "::1": true, "[::1]": true, "0.0.0.0": false, "": false, "192.168.1.2": false, "example.com": false} {
		if got := loopbackHost(host); got != want {
			t.Errorf("%q: %v, want %v", host, got, want)
		}
	}
}

// freePort is a port nothing listens on, for a test to start a gh-mini on.
func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	addr, _ := ln.Addr().(*net.TCPAddr)
	return strconv.Itoa(addr.Port)
}

// started runs gh-mini in the foreground, and returns once it serves, with
// what it wrote and a function stopping it as ^C does.
type started struct {
	stdout, stderr *syncBuffer
	// done is closed when it ends, with err
	done   chan struct{}
	err    error
	cancel func()
}

// stop stops it as ^C does, and waits until it ends.
func (s *started) stop(t *testing.T) {
	t.Helper()
	s.cancel()
	select {
	case <-s.done:
	case <-time.After(10 * time.Second):
		t.Error("gh-mini did not stop")
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// waitOut waits until w has written want.
func waitOut(t *testing.T, w *syncBuffer, want string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(w.String(), want); {
		if time.Now().After(deadline) {
			t.Fatalf("waiting for %q in:\n%s", want, w.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// startRun runs gh-mini with args in this process, until stop is called.
// ^C is the process's own, so a gh-mini run here stops by its context
// instead: runCtx is run with a context of its own.
func startRun(t *testing.T, args ...string) *started {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &started{stdout: &syncBuffer{}, stderr: &syncBuffer{}, done: make(chan struct{}), cancel: cancel}
	go func() {
		defer close(s.done)
		s.err = runCtx(ctx, append([]string{"--no-open", "--preview-port", "0"}, args...), s.stdout, s.stderr)
	}()
	t.Cleanup(func() { s.stop(t) })
	return s
}

// urlOf is the URL a gh-mini told it serves at.
func urlOf(t *testing.T, out string) string {
	t.Helper()
	_, after, ok := strings.Cut(out, " at ")
	if !ok {
		t.Fatalf("no URL in %q", out)
	}
	url, _, _ := strings.Cut(after, "\n")
	url, _, _ = strings.Cut(url, ", on the gh-mini")
	return url
}

func status(t *testing.T, url string) int {
	t.Helper()
	res, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// A second gh-mini on the port opens its directory in the first, serves
// it while it runs, and gives a file of a directory served there.
func TestRunOpensInServerOnPort(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	port := freePort(t)
	root := mkdirs(t)
	other := realPath(t.TempDir())
	first := startRun(t, "--host", "127.0.0.1", "-p", port, root)
	waitOut(t, first.stdout, "gh-mini: serving "+root+" at http://127.0.0.1:"+port+server.DirPrefix(root)+"/\n")

	second := startRun(t, "--host", "127.0.0.1", "-p", port, other)
	waitOut(t, second.stdout, ", on the gh-mini on port "+port)
	url := urlOf(t, second.stdout.String())
	if want := "http://127.0.0.1:" + port + server.DirPrefix(other) + "/"; url != want {
		t.Errorf("opened at %s, want %s", url, want)
	}
	if code := status(t, url); code != http.StatusOK {
		t.Errorf("GET %s: %d", url, code)
	}

	// A file in the directory the first serves is given there, though
	// alone it would serve its own directory
	third := startRun(t, "--host", "127.0.0.1", "-p", port, filepath.Join(root, "a", "b", "c.md"))
	waitOut(t, third.stdout, ", on the gh-mini on port "+port)
	if got, want := urlOf(t, third.stdout.String()), "http://127.0.0.1:"+port+server.DirPrefix(root)+"/a/b/c.md"; got != want {
		t.Errorf("file opened at %s, want %s", got, want)
	}

	var out strings.Builder
	if err := list(&out); err != nil {
		t.Fatal(err)
	}
	if want := fmt.Sprintf("%s\t\t%s\n%s\t\t%s\n", port, other, port, root); out.String() != want && !strings.Contains(out.String(), other) {
		t.Errorf("--list = %q, want %q", out.String(), want)
	}

	// ^C in the second stops serving its directory, and the first keeps
	// serving its own. The server lets go of it once it finds the
	// request held closed, a moment after the second ends
	second.stop(t)
	waitStatus(t, url, http.StatusNotFound)
	if code := status(t, "http://127.0.0.1:"+port+server.DirPrefix(root)+"/"); code != http.StatusOK {
		t.Errorf("the first's directory after ^C in the second: %d", code)
	}

	// ^C in the third leaves the first's directory served, which the
	// third held too, and --shutdown finds the second's no longer served
	third.stop(t)
	if code := status(t, "http://127.0.0.1:"+port+server.DirPrefix(root)+"/"); code != http.StatusOK {
		t.Errorf("the first's directory after ^C in the third: %d", code)
	}
	if err := shutdown([]stopTarget{parseTarget(other)}, io.Discard); err == nil {
		t.Error("--shutdown of a directory no longer served: no error")
	}
}

// waitStatus waits until url answers with want.
func waitStatus(t *testing.T, url string, want int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; {
		code := status(t, url)
		if code == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s: %d, want %d", url, code, want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Options of a directory given again open it again with them, which its
// tabs are told of; flags of the server are told to have no effect.
func TestRunReopens(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	port := freePort(t)
	root := mkdirs(t)
	first := startRun(t, "--host", "127.0.0.1", "-p", port, root)
	waitOut(t, first.stdout, "gh-mini: serving "+root)

	second := startRun(t, "--host", "127.0.0.1", "-p", port, "--theme", "dark", "--no-changes", root)
	waitOut(t, second.stdout, ", on the gh-mini on port "+port)
	if !strings.Contains(second.stderr.String(), "--theme has no effect") {
		t.Errorf("stderr does not tell --theme has no effect:\n%s", second.stderr.String())
	}
	if code := status(t, "http://127.0.0.1:"+port+server.DirPrefix(root)+"/_mini/changes"); code != http.StatusNotFound {
		t.Errorf("the changes page after --no-changes: %d", code)
	}
}

// A gh-mini meant for this machine is not opened in a server listening to
// others.
func TestRunRefusesWiderServer(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	port := freePort(t)
	first := startRun(t, "--host", "0.0.0.0", "-p", port, mkdirs(t))
	waitOut(t, first.stdout, "gh-mini: serving")
	err := runCtx(context.Background(), []string{"--no-open", "--host", "localhost", "-p", port, t.TempDir()}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "listens to other machines") {
		t.Errorf("err = %v", err)
	}
}

// A server of another version is not asked to open a directory.
func TestRunRefusesOtherVersion(t *testing.T) {
	states := t.TempDir()
	t.Setenv("XDG_STATE_HOME", states)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer ts.Close()
	addr, _ := ts.Listener.Addr().(*net.TCPAddr)
	dir, _ := instance.Dir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	old := fmt.Sprintf(`{"pid":1,"port":%d,"dir":"/old","url":%q,"token":"x"}`, addr.Port, ts.URL)
	if err := os.WriteFile(filepath.Join(dir, "1.json"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	err := runCtx(context.Background(), []string{"--no-open", "--host", "127.0.0.1", "-p", strconv.Itoa(addr.Port), t.TempDir()}, io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "--shutdown "+strconv.Itoa(addr.Port)) {
		t.Errorf("err = %v", err)
	}
}

// Two gh-mini started at once on a port make one server.
func TestRunLockRace(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	port := freePort(t)
	a, b := mkdirs(t), realPath(t.TempDir())
	ra := startRun(t, "--host", "127.0.0.1", "-p", port, a)
	rb := startRun(t, "--host", "127.0.0.1", "-p", port, b)
	for _, r := range []*started{ra, rb} {
		waitOut(t, r.stdout, "gh-mini: serving")
	}
	for _, r := range []*started{ra, rb} {
		select {
		case <-r.done:
			t.Fatalf("a gh-mini ended: %v\n%s", r.err, r.stderr.String())
		default:
		}
	}
	var out strings.Builder
	if err := list(&out); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out.String(), port+"\t"); n != 2 {
		t.Errorf("--list shows %d directories on port %s, want both:\n%s", n, port, out.String())
	}
}

// A line of --list stops serving that directory on that port only, and
// the server once it serves none.
func TestShutdownByLine(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	port := freePort(t)
	root := mkdirs(t)
	err := runCtx(context.Background(), []string{"-b", "--no-open", "--preview-port", "0", "--host", "127.0.0.1", "-p", port, root}, io.Discard, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := list(&out); err != nil {
		t.Fatal(err)
	}
	targets, err := targetsOf(strings.NewReader(out.String()))
	if err != nil || len(targets) != 1 {
		t.Fatalf("targets of %q: %+v, %v", out.String(), targets, err)
	}
	var stderr strings.Builder
	if err := shutdown(targets, &stderr); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		out.Reset()
		if err := list(&out); err == nil && out.String() == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("still listed: %q", out.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
}
