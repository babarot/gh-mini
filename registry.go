package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/babarot/gh-mini/internal/instance"
	"github.com/babarot/gh-mini/internal/server"
)

// registry is what a server serves: the directory of the gh-mini that
// started it, and those opened in it since by others. A directory opened
// by a gh-mini in the foreground is served while that gh-mini runs, one
// opened with --background until --shutdown names it; the server stops
// once it serves none.
type registry struct {
	site *server.Site
	// empty is called once no directory is served
	empty func()

	mu   sync.Mutex
	dirs map[string]*entry
	// stopping tells that the server serves none and is stopping: a
	// directory opened now would be served for a moment only
	stopping bool
}

type entry struct {
	// srv is nil while the directory is opened again
	srv *server.Server
	// holds counts the gh-mini in the foreground serving it
	holds      int
	background bool
	// done is closed when the directory is no longer served
	done chan struct{}
}

func newRegistry(site *server.Site, empty func()) *registry {
	return &registry{site: site, empty: sync.OnceFunc(empty), dirs: map[string]*entry{}}
}

// Open opens a directory as req asks, or for a file in a directory served
// already, gives it there: serving its directory apart would hide that
// part of the one served, and change what the tabs open on it show.
func (g *registry) Open(req instance.OpenRequest) (instance.OpenReply, func(), <-chan struct{}, error) {
	root, err := checkRoot(req.Root)
	if err != nil {
		return instance.OpenReply{}, nil, nil, err
	}
	if !strings.HasPrefix(req.Path, "/") {
		return instance.OpenReply{}, nil, nil, fmt.Errorf("not a path in the directory: %q", req.Path)
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopping {
		return instance.OpenReply{}, nil, nil, errors.New("the gh-mini on this port is stopping: run gh-mini again")
	}
	var e *entry
	path := req.Path
	if req.Path != "/" && !req.Explicit {
		if e, path = g.closest(filepath.Join(root, filepath.FromSlash(req.Path))); e != nil {
			root = e.srv.Root()
		}
	}
	if e == nil {
		path = req.Path
		e = g.dirs[root]
	}
	switch {
	case e == nil:
		srv, err := g.site.Open(dirOptions(root, req.Options))
		if err != nil {
			return instance.OpenReply{}, nil, nil, err
		}
		e = &entry{srv: srv, done: make(chan struct{})}
		g.dirs[root] = e
	case req.Explicit:
		// Opened again with the options asked for, which the tabs on it
		// are told of
		e.srv.Close()
		e.srv = nil
		srv, err := g.site.Open(dirOptions(root, req.Options))
		if err != nil {
			g.remove(root, e)
			return instance.OpenReply{}, nil, nil, err
		}
		e.srv = srv
		srv.TellOpened()
	}
	reply := instance.OpenReply{Path: e.srv.Base() + path, Dir: root}
	if req.Background {
		e.background = true
		return reply, func() {}, nil, nil
	}
	e.holds++
	release := sync.OnceFunc(func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		e.holds--
		if e.holds == 0 && !e.background && g.dirs[root] == e {
			g.remove(root, e)
		}
	})
	return reply, release, e.done, nil
}

// closest is the directory served that holds file, the innermost one,
// and the URL path of file in it.
func (g *registry) closest(file string) (*entry, string) {
	var found *entry
	var path string
	for root, e := range g.dirs {
		rel, err := filepath.Rel(root, file)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if found == nil || len(root) > len(found.srv.Root()) {
			found, path = e, "/"+filepath.ToSlash(rel)
		}
	}
	return found, path
}

// remove stops serving a directory, and the server once it serves none.
func (g *registry) remove(root string, e *entry) {
	delete(g.dirs, root)
	close(e.done)
	if e.srv != nil {
		e.srv.Close()
	}
	if len(g.dirs) == 0 {
		g.stopping = true
		go g.empty()
	}
}

// Close stops serving a directory.
func (g *registry) Close(dir string) bool {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	e := g.dirs[dir]
	if e == nil {
		return false
	}
	g.remove(dir, e)
	return true
}

// Dirs are the directories served, by their paths.
func (g *registry) Dirs() []instance.Served {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]instance.Served, 0, len(g.dirs))
	for root, e := range g.dirs {
		out = append(out, instance.Served{Dir: root, Repo: e.srv.Repo(), Path: e.srv.Base() + "/", Background: e.background})
	}
	slices.SortFunc(out, func(a, b instance.Served) int { return strings.Compare(a.Dir, b.Dir) })
	return out
}

// checkRoot makes sure a directory asked for is one, as the server finds
// it: the gh-mini asking resolved it, but the server does not take its
// word.
func checkRoot(root string) (string, error) {
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("not an absolute path: %s", root)
	}
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("not a directory: " + root)
	}
	return real, nil
}

// dirOptions are the server's options of a directory, from the ones asked
// for.
func dirOptions(root string, o instance.DirOptions) server.DirOptions {
	return server.DirOptions{
		Root:         root,
		Name:         filepath.Base(root),
		Skip:         o.Skip,
		Translations: o.Translations,
		Reload:       !o.NoReload,
		NoChanges:    o.NoChanges,
	}
}
