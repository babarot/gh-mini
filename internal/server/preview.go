package server

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"
)

// HTML files are previewed in an iframe from a second port, at an origin
// of each directory's own, <id>.localhost: a file's scripts run in full,
// modules and fetch included, yet reach neither gh-mini's pages and API
// nor the files of another directory the server serves. The preview port
// is one for every directory, which it tells apart by the name.
//
// The preview port answers what a preview's own origin asks, whatever it
// loads: its images and scripts, a link followed in it, a reload. Anything
// else must carry a token, which a page showing a preview puts in the
// iframe's URL: an HMAC of the directory's id and an expiry, with a key of
// the process. It is kept nowhere, and serves again until it expires, as a
// browser may load the iframe's URL again. A page on another site framing
// or linking a preview has neither: it is cross-site, and has no token.
//
// Cookies cannot do it: <id>.localhost is a site of its own, so the iframe
// on a localhost page is cross-site, and is sent no SameSite cookie of
// localhost, while a cookie it sets itself is a third-party one, which
// Safari and private windows block. Processes on this machine are no
// concern: the main port already serves them every file.

func newPreviewToken() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// previewTokenParam is the query parameter of the iframe's URL that holds
// the token, named not to clash with a page's own.
const previewTokenParam = "gh-mini-preview"

// previewTokenTTL is how long a token serves. A page showing a preview
// makes another each time it is rendered, live reload included; only an
// iframe loaded again with the page left as it is, as on coming back to
// it, uses one again.
const previewTokenTTL = 24 * time.Hour

// previewID is the name, under localhost, of a directory's previews,
// which stays the same from run to run.
func previewID(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}

// previewToken lets the iframe of a page load a directory's preview until
// the token expires.
func (site *Site) previewToken(id string, now time.Time) string {
	exp := strconv.FormatInt(now.Add(previewTokenTTL).Unix(), 10)
	return exp + "." + site.previewMAC(id, exp)
}

func (site *Site) validPreviewToken(id, token string, now time.Time) bool {
	exp, mac, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	t, err := strconv.ParseInt(exp, 10, 64)
	if err != nil || now.Unix() >= t {
		return false
	}
	return hmac.Equal([]byte(mac), []byte(site.previewMAC(id, exp)))
}

func (site *Site) previewMAC(id, exp string) string {
	h := hmac.New(sha256.New, site.previewKey)
	h.Write([]byte(id + "\n" + exp))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// openPreview lets the preview port serve a directory; closePreview stops
// it, unless another server of the directory took its place since.
func (site *Site) openPreview(s *Server) {
	site.previewMu.Lock()
	defer site.previewMu.Unlock()
	site.previews[s.previewID] = s
}

func (site *Site) closePreview(s *Server) {
	site.previewMu.Lock()
	defer site.previewMu.Unlock()
	if site.previews[s.previewID] == s {
		delete(site.previews, s.previewID)
	}
}

// previewDir is the directory a request to the preview port names, by
// its Host, or nil.
func (site *Site) previewDir(r *http.Request) *Server {
	id, ok := strings.CutSuffix(hostname(r.Host), ".localhost")
	if !ok || strings.Contains(id, ".") {
		return nil
	}
	site.previewMu.Lock()
	defer site.previewMu.Unlock()
	return site.previews[id]
}

// PreviewHandler serves the files under each directory's root as they are,
// for the server on ServerOptions.PreviewPort.
func (site *Site) PreviewHandler() http.Handler {
	return site.checkHost(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s := site.previewDir(r)
		if s == nil || (r.Header.Get("Sec-Fetch-Site") != "same-origin" &&
			!site.validPreviewToken(s.previewID, r.URL.Query().Get(previewTokenParam), time.Now())) {
			http.NotFound(w, r)
			return
		}
		s.servePreview(w, r)
	}))
}

// PreviewHandler is the site's preview handler.
func (s *Server) PreviewHandler() http.Handler {
	return s.site.PreviewHandler()
}

func (s *Server) servePreview(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if rel == "" {
		rel = "."
	}
	info, err := s.ws.FS().Stat(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if info.IsDir() {
		// Relative URLs in its index.html resolve against the slash
		if !strings.HasSuffix(r.URL.Path, "/") {
			u := *r.URL
			u.Path = dirHref(rel)
			http.Redirect(w, r, u.RequestURI(), http.StatusMovedPermanently)
			return
		}
		rel = path.Join(rel, "index.html")
		if info, err = s.ws.FS().Stat(rel); err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
	}
	if !info.Mode().IsRegular() {
		// A named pipe or a device would keep the request waiting
		http.NotFound(w, r)
		return
	}
	f, err := s.ws.FS().Open(rel)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("ETag", fileETag(info))
	http.ServeContent(w, r, info.Name(), info.ModTime(), f)
}

// previews tells whether HTML files are previewed for a request: only at
// a loopback name, as <id>.localhost is this machine to the browser, and
// another one to a browser on another.
func (s *Server) previews(r *http.Request) bool {
	return s.site.opts.PreviewPort != 0 && loopback(r.Host)
}

// htmlPreview tells whether an HTML file's page shows its preview: when the
// URL asks for it, else when the setting says so. Only for a visit typed
// in, or from a page of this directory or the list of them: a page on
// another site, or of another directory the server serves, linking here
// must not get this page to run the file.
func (s *Server) htmlPreview(r *http.Request, settings map[string]string) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin":
		if !s.fromOwnPage(r) {
			return false
		}
	case "none":
	default:
		return false
	}
	q := r.URL.Query()
	switch {
	case q.Get("plain") == "1":
		return false
	case q.Get("preview") == "1":
		return true
	}
	return settings["htmlPreview"] == "true"
}

// fromOwnPage tells whether a request comes from a page of this directory,
// or from the list of directories at the top.
func (s *Server) fromOwnPage(r *http.Request) bool {
	ref, err := url.Parse(r.Referer())
	if err != nil || ref.Host != r.Host {
		return false
	}
	// Routed as the page was, so that a page of a directory served inside
	// this one is not taken for one of this one's
	return s.base == "" || ref.Path == "/" || s.site.dirFor(cleanPath(ref.Path)) == s
}

// previewURL is the file in the iframe of a page showing its preview.
func (s *Server) previewURL(rel string) string {
	return s.previewOrigin() + href(rel) + "?" + previewTokenParam + "=" + s.site.previewToken(s.previewID, time.Now())
}

// previewOrigin is the origin of the directory's previews.
func (s *Server) previewOrigin() string {
	return "http://" + net.JoinHostPort(s.previewID+".localhost", strconv.Itoa(s.site.opts.PreviewPort))
}
