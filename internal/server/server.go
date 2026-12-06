// Package server serves a directory of files as a small, local GitHub: a
// file tree, directory pages that list their files and show their README,
// and files rendered as GitHub renders them.
package server

import (
	"crypto/rand"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"os/exec"
	"path"
	"slices"
	"sync"
	"time"

	"github.com/babarot/gh-mini/internal/markdown"
	"github.com/babarot/gh-mini/internal/workspace"
)

//go:embed assets
var assets embed.FS

// ServerOptions configure what every directory a server serves shares.
type ServerOptions struct {
	// Theme is the theme used until the viewer picks another.
	Theme string
	// ThemesDir holds the viewer's own themes, one CSS file each.
	ThemesDir string
	// PreviewPort is the port PreviewHandler is served on, on the same
	// host; zero turns HTML previews off.
	PreviewPort int
	// Version and Revision are shown in the About dialog; Revision is the
	// full hash of the commit built from, or empty.
	Version  string
	Revision string
	// Hosts are the names, other than localhost, the server answers to;
	// it answers to any IP address
	Hosts []string
}

// DirOptions configure one directory a server serves.
type DirOptions struct {
	// Root is the absolute path of the directory to serve.
	Root string
	// Name is shown as the repository name.
	Name string
	// Skip lists file and directory names left out of the tree.
	Skip []string
	// Translations are the layouts translations are named by, as
	// --translations takes them; empty for the default.
	Translations string
	// Reload makes pages reload when the files they show change.
	Reload bool
	// NoChanges keeps gh-mini from reading what changed since the last
	// commit, and from showing it.
	NoChanges bool
}

// Site holds what the directories a server serves share: its options, its
// own files, and what tells this process from the one before it.
type Site struct {
	opts   ServerOptions
	static *staticFiles
	// boot tells this process from the one before it: a page from an
	// earlier run reloads when the event stream gives another one
	boot string
	// gh is the path of gh, which tells the branch's pull request and the
	// gist's owner and description, or "" when it is not found
	gh string
	// streams are the browsers' event streams
	streams streams
	// previewKey signs the tokens of HTML previews, and previews are the
	// directories the preview port serves, by their previewID
	previewKey []byte
	previewMu  sync.Mutex
	previews   map[string]*Server
	// dirs are the directories the site routes to, by their keys
	dirsMu sync.Mutex
	dirs   map[string]*Server
}

// NewSite makes the part of a server its directories share.
func NewSite(opts ServerOptions) *Site {
	site := &Site{opts: opts, static: newStaticFiles(), boot: newPreviewToken(), previewKey: make([]byte, 32), previews: map[string]*Server{}, dirs: map[string]*Server{}}
	_, _ = rand.Read(site.previewKey)
	site.gh, _ = exec.LookPath("gh")
	// A default theme that does not exist would leave pages unstyled
	// with nothing to say why
	if opts.Theme != "" && !slices.Contains(site.themes(), opts.Theme) {
		log.Printf("gh-mini: no theme %q in %s; using %s", opts.Theme, opts.ThemesDir, builtinTheme)
		site.opts.Theme = ""
	}
	return site
}

// Server serves one directory.
type Server struct {
	site    *Site
	opts    DirOptions
	ws      *workspace.Workspace
	watcher *workspace.Watcher
	md      *markdown.Renderer
	tmpl    *template.Template
	// mux routes the paths under the directory's base, with the base taken
	// off
	mux     *http.ServeMux
	hub     *hub
	renders *renderCache
	// previewID names the directory's previews, under localhost
	previewID string
	// translations are the layouts of DirOptions.Translations, none when
	// they are off
	translations translationLayouts
	// serving is the root as the About dialog shows it
	serving string
	// key tells this directory from the others a server may serve: the
	// path it is known by, as dirPrefix gives it
	key string
	// base is put before the URLs of the pages and the APIs of this
	// directory: "" while the directory is served from the root
	base string
	// basePath is base unescaped, which requests are routed by
	basePath string
	// gen tells this server of the directory from one before it, which
	// numbered its changes on its own
	gen   string
	prs   ghCache[pullRequest]
	gists ghCache[gistDetails]
}

// New makes a site for one directory and opens the directory in it, to
// be served from the root by the Server's Handler.
func New(sopts ServerOptions, dopts DirOptions) (*Server, error) {
	s, err := NewSite(sopts).openAt("", dopts)
	if err != nil {
		return nil, err
	}
	s.site.openPreview(s)
	return s, nil
}

// Open opens a directory for the site to serve under its key and, when
// reloading is on, starts watching it. Closing the Server stops serving it.
func (site *Site) Open(opts DirOptions) (*Server, error) {
	home := homeDir()
	if err := checkKey(opts.Root, home); err != nil {
		return nil, fmt.Errorf("%s is %w", opts.Root, err)
	}
	s, err := site.openAt(dirPrefix(opts.Root, home), opts)
	if err != nil {
		return nil, err
	}
	if err := site.addDir(s); err != nil {
		s.Close()
		return nil, err
	}
	// Only once it is the directory's server, not to take the previews
	// of another serving it already
	site.openPreview(s)
	return s, nil
}

// openAt opens a directory to serve under base, a path such as "/docs"
// put before its URLs, or "" for the root.
func (site *Site) openAt(base string, opts DirOptions) (*Server, error) {
	opts.Translations = normalizeTranslations(opts.Translations)
	translations, err := parseTranslations(opts.Translations)
	if err != nil {
		return nil, fmt.Errorf("translations %w", err)
	}
	wsOpts := workspace.Options{Root: opts.Root, Name: opts.Name, Skip: opts.Skip, NoStatus: opts.NoChanges}
	if !opts.Reload {
		// Nothing tells when files change, so look again now and then
		wsOpts.MaxAge = 2 * time.Second
	}
	ws, err := workspace.Open(wsOpts)
	if err != nil {
		return nil, err
	}
	home := homeDir()
	s := &Server{
		site:    site,
		opts:    opts,
		ws:      ws,
		md:      markdown.New(),
		hub:     newHub(),
		renders: newRenderCache(maxRenderCache),
		serving: shortenHome(opts.Root, home),
		key:     dirPrefix(opts.Root, home),
		base:    base,
		gen:     newPreviewToken(),

		translations: translations,
	}
	s.previewID = previewID(s.key)
	s.basePath, _ = url.PathUnescape(base)
	s.tmpl, err = template.New("page.html").Funcs(template.FuncMap{
		"href":    s.href,
		"dirHref": s.dirHref,
		"join":    path.Join,
		"inc":     func(i int) int { return i + 1 },
	}).ParseFS(assets, "assets/page.html")
	if err != nil {
		ws.Close()
		return nil, err
	}
	if opts.Reload {
		s.watcher, err = workspace.Watch(ws, site.opts.ThemesDir, s.notify)
		if err != nil {
			ws.Close()
			return nil, err
		}
	}
	s.mux = s.dirMux()
	return s, nil
}

// Close stops watching and closes the root.
// Repo is the GitHub repository of the origin remote, "owner/name", or ""
// for a directory without one.
func (s *Server) Repo() string {
	return s.ws.Repo()
}

func (s *Server) Close() error {
	s.site.removeDir(s)
	s.site.closePreview(s)
	if s.watcher != nil {
		s.watcher.Close()
	}
	return s.ws.Close()
}

// Handler serves the directory alone, from the root: the site's own files
// under /_mini/, and everything else from the directory.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/_mini/static/", s.site.static)
	mux.HandleFunc("/_mini/theme/", s.site.serveTheme)
	mux.HandleFunc("/_mini/events", s.site.serveEvents)
	mux.HandleFunc("/_mini/dirs", s.site.serveDirs)
	mux.Handle("/", s.mux)
	return s.site.checkHost(mux)
}

// dirMux routes the directory's API and pages, at paths with its base
// taken off.
func (s *Server) dirMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/_mini/api/tree", s.serveTree)
	mux.HandleFunc("/_mini/api/status", s.serveStatus)
	mux.HandleFunc("/_mini/api/branch", s.serveBranch)
	mux.HandleFunc("/_mini/api/pr", s.servePR)
	mux.HandleFunc("/_mini/api/gist", s.serveGist)
	mux.HandleFunc("/_mini/changes", s.serveChangesPage)
	mux.HandleFunc("/_mini/api/changes", s.serveChanges)
	mux.HandleFunc("/", s.servePath)
	return mux
}

// serveTree serves the tree as JSON. The browser asks again on every page,
// and gets 304 while the tree is the same.
func (s *Server) serveTree(w http.ResponseWriter, r *http.Request) {
	// ?path= gives the entries of one directory, for those the tree
	// leaves out
	if r.URL.Query().Has("path") {
		n, err := s.ws.Subtree(r.URL.Query().Get("path"))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(n)
		return
	}
	snap := s.ws.Snapshot()
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", snap.TreeETag)
	if r.Header.Get("If-None-Match") == snap.TreeETag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(snap.TreeJSON)
}

// serveBranch serves where the branch stands against its base as JSON,
// null on the base itself or without one. It is read again whenever HEAD
// or a branch of origin moves.
func (s *Server) serveBranch(w http.ResponseWriter, r *http.Request) {
	b := s.ws.Branch()
	if b != nil && b.OnBase {
		b = nil
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(b)
}

// serveStatus serves what changed since the last commit as JSON, with an
// ETag as the tree has.
func (s *Server) serveStatus(w http.ResponseWriter, r *http.Request) {
	snap := s.ws.Snapshot()
	_, b, etag := s.statusFor(snap, s.settings(r))
	if b == nil {
		// Nothing to show: outside a repository, or with Changes off
		b, etag = []byte(`{"git":false,"files":{},"added":0,"deleted":0}`), `"none"`
	}
	// The settings, in a cookie, tell what is left out
	w.Header().Set("Vary", "Cookie")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", etag)
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}
