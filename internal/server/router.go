package server

import (
	"cmp"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// A server serves each directory under the path it is known by, its key:
// /~/notes/README.md is README.md of ~/notes. The site routes a request to
// the directory whose key is the longest one the path starts with, so that
// a directory served inside another hides that part of it, and answers /
// with the list of the directories. Its own files, the themes and the
// event stream are under /_mini/, which no key starts with.

// errReserved tells a directory whose key would be a path the site keeps.
var errReserved = errors.New("gh-mini cannot serve it")

// checkKey refuses a directory whose key is a path the site keeps: the
// root of the file system, which would be the list, and a directory out
// of the home directory whose path starts with ~ or _mini, which would be
// one under it or the site's own.
func checkKey(root, home string) error {
	key := dirPrefix(root, home)
	first, _, _ := strings.Cut(strings.TrimPrefix(key, "/"), "/")
	inHome := strings.HasPrefix(shortenHome(root, home), "~")
	switch {
	case key == "":
		return fmt.Errorf("the root of the file system: %w", errReserved)
	case first == "_mini":
		return fmt.Errorf("a path starting with /_mini: %w", errReserved)
	case first == "~" && !inHome:
		return fmt.Errorf("a path starting with /~ out of the home directory: %w", errReserved)
	}
	return nil
}

// addDir lets the site route to a directory, unless another server of it
// is open already.
func (site *Site) addDir(s *Server) error {
	site.dirsMu.Lock()
	defer site.dirsMu.Unlock()
	if site.dirs[s.base] != nil {
		return fmt.Errorf("%s is served already", s.opts.Root)
	}
	site.dirs[s.base] = s
	return nil
}

// removeDir stops routing to a directory, unless another server of it
// took its place.
func (site *Site) removeDir(s *Server) {
	site.dirsMu.Lock()
	defer site.dirsMu.Unlock()
	if site.dirs[s.base] == s {
		delete(site.dirs, s.base)
	}
}

// dirFor is the directory an escaped path is in, by the longest key it
// starts with, or nil.
func (site *Site) dirFor(p string) *Server {
	site.dirsMu.Lock()
	defer site.dirsMu.Unlock()
	var found *Server
	for base, s := range site.dirs {
		if (p == base || strings.HasPrefix(p, base+"/")) && (found == nil || len(base) > len(found.base)) {
			found = s
		}
	}
	return found
}

// Dirs are the directories the site serves, by their keys.
func (site *Site) Dirs() []*Server {
	site.dirsMu.Lock()
	defer site.dirsMu.Unlock()
	out := make([]*Server, 0, len(site.dirs))
	for _, s := range site.dirs {
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b *Server) int { return cmp.Compare(a.base, b.base) })
	return out
}

// Handler routes the site's own files under /_mini/, / to the list of the
// directories, and anything else to the directory it is in.
func (site *Site) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/_mini/static/", site.static)
	mux.HandleFunc("/_mini/theme/", site.serveTheme)
	mux.HandleFunc("/_mini/events", site.serveEvents)
	// The mux redirects a path not clean, such as //a or /a/../b, before
	// it gets here, prefix and all
	mux.HandleFunc("/", site.route)
	return site.checkHost(mux)
}

func (site *Site) route(w http.ResponseWriter, r *http.Request) {
	p := r.URL.EscapedPath()
	if p == "/" {
		site.serveList(w, r, http.StatusOK)
		return
	}
	s := site.dirFor(p)
	if s == nil || strings.HasPrefix(p, "/_mini/") {
		site.serveList(w, r, http.StatusNotFound)
		return
	}
	rest := strings.TrimPrefix(p, s.base)
	if rest == "" {
		http.Redirect(w, r, withQuery(s.base+"/", r), http.StatusMovedPermanently)
		return
	}
	// The directory sees the path under it, as it would served alone
	r2 := new(http.Request)
	*r2 = *r
	u := *r.URL
	u.Path, _ = url.PathUnescape(rest)
	u.RawPath = rest
	r2.URL = &u
	s.mux.ServeHTTP(w, r2)
}

// listView is what list.html shows.
type listView struct {
	Static string
	Theme  string
	Mode   string
	// NotFound tells that nothing is served at the path asked for
	NotFound bool
	// Shown tells that the list is shown, to this machine only
	Shown bool
	Dirs  []listedDir
}

type listedDir struct {
	Name string
	Path string
	Href string
}

// serveList shows the directories the site serves, to a browser on this
// machine only: a page opened from another machine is not shown the paths
// of every directory.
func (site *Site) serveList(w http.ResponseWriter, r *http.Request, code int) {
	v := listView{
		Static:   site.static.prefix(),
		Theme:    site.listTheme(r),
		NotFound: code == http.StatusNotFound,
		Shown:    loopback(r.Host),
	}
	if stored := storedSettings(r); stored["mode"] == "light" || stored["mode"] == "dark" {
		v.Mode = stored["mode"]
	}
	if v.Shown {
		for _, s := range site.Dirs() {
			name := s.ws.Repo()
			if name == "" {
				name = s.opts.Name
			}
			v.Dirs = append(v.Dirs, listedDir{Name: name, Path: s.serving, Href: s.base + "/"})
		}
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.WriteHeader(code)
	if err := listTmpl.Execute(w, v); err != nil {
		fmt.Fprintf(w, "<pre>%s</pre>", template.HTMLEscapeString(err.Error()))
	}
}

// listTheme is the theme the viewer picked, as the directories' pages show
// it.
func (site *Site) listTheme(r *http.Request) string {
	if t := storedSettings(r)["theme"]; t != "" && (t == builtinTheme || slices.Contains(site.themes(), t)) {
		return t
	}
	return cmp.Or(site.opts.Theme, builtinTheme)
}

var listTmpl = template.Must(template.ParseFS(assets, "assets/list.html"))

// Base is the path the directory's pages are under, "" when it is served
// from the root.
func (s *Server) Base() string {
	return s.base
}
