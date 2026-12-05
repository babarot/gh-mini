package server

import (
	"html"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testPreviewPort = 7000

func newPreviewServer(t *testing.T) (*Server, string) {
	t.Helper()
	root, themes := newTestRepo(t)
	for name, body := range map[string]string{
		"site/index.html":   `<link rel="stylesheet" href="style.css">`,
		"site/style.css":    "body { color: red }",
		"site/app.js":       "console.log(1)",
		"site/nested/a.txt": "a",
	} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), []byte(body))
	}
	srv, err := New(ServerOptions{ThemesDir: themes, PreviewPort: testPreviewPort}, DirOptions{Root: root, Name: "repo"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv, root
}

// previewGet asks the preview port for a file of srv's directory, by its
// name under localhost.
func previewGet(t *testing.T, srv *Server, method, target string, edit ...func(*http.Request)) response {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Host = srv.previewID + ".localhost:7000"
	for _, f := range edit {
		f(req)
	}
	rec := httptest.NewRecorder()
	srv.PreviewHandler().ServeHTTP(rec, req)
	return response{code: rec.Code, header: rec.Header(), body: rec.Body.String()}
}

// withToken puts a token in the URL, as a page showing srv's preview does.
func withToken(srv *Server) func(*http.Request) {
	return withTokenOf(srv, srv.site.previewToken(srv.previewID, time.Now()))
}

func withTokenOf(_ *Server, token string) func(*http.Request) {
	return func(r *http.Request) {
		q := r.URL.Query()
		q.Set(previewTokenParam, token)
		r.URL.RawQuery = q.Encode()
	}
}

func TestPreviewServer(t *testing.T) {
	srv, _ := newPreviewServer(t)
	token := withToken(srv)

	for target, ctype := range map[string]string{
		"/site/index.html": "text/html; charset=utf-8",
		"/site/app.js":     "text/javascript; charset=utf-8",
		"/site/style.css":  "text/css; charset=utf-8",
		"/site/":           "text/html; charset=utf-8",
	} {
		for name, auth := range map[string]func(*http.Request){"token": token, "same origin": sameOrigin} {
			r := previewGet(t, srv, http.MethodGet, target, auth)
			if r.code != http.StatusOK || r.header.Get("Content-Type") != ctype {
				t.Errorf("%s with %s: status %d, Content-Type %q", target, name, r.code, r.header.Get("Content-Type"))
			}
		}
	}
	// The token stays on the way to the slash
	if r := previewGet(t, srv, http.MethodGet, "/site", token); r.code != http.StatusMovedPermanently ||
		!strings.HasPrefix(r.header.Get("Location"), "/site/?"+previewTokenParam+"=") {
		t.Errorf("/site: status %d to %q", r.code, r.header.Get("Location"))
	}
	for _, target := range []string{"/site/nested/", "/nope.html", "/link/secret.txt", "/_mini/api/tree"} {
		if r := previewGet(t, srv, http.MethodGet, target, token); r.code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", target, r.code)
		}
	}
	if r := previewGet(t, srv, http.MethodPost, "/site/index.html", token); r.code != http.StatusMethodNotAllowed {
		t.Errorf("POST: status %d", r.code)
	}
	now := time.Now()
	for name, edit := range map[string][]func(*http.Request){
		"nothing":       nil,
		"typed in":      {withHeader("Sec-Fetch-Site", "none")},
		"another site":  {withHeader("Sec-Fetch-Site", "cross-site")},
		"same site":     {withHeader("Sec-Fetch-Site", "same-site")},
		"wrong token":   {withTokenOf(srv, "x")},
		"forged token":  {withTokenOf(srv, strconv.FormatInt(now.Add(time.Hour).Unix(), 10)+".AAAA")},
		"expired token": {withTokenOf(srv, srv.site.previewToken(srv.previewID, now.Add(-previewTokenTTL-time.Second)))},
		"another dir's": {withTokenOf(srv, srv.site.previewToken(previewID("/elsewhere"), now))},
		"no name":       {sameOrigin, func(r *http.Request) { r.Host = "localhost:7000" }},
		"another name":  {sameOrigin, func(r *http.Request) { r.Host = "nope.localhost:7000" }},
		"under a name":  {sameOrigin, func(r *http.Request) { r.Host = "a." + srv.previewID + ".localhost:7000" }},
		"an address":    {sameOrigin, func(r *http.Request) { r.Host = "127.0.0.1:7000" }},
	} {
		if r := previewGet(t, srv, http.MethodGet, "/site/index.html", edit...); r.code != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", name, r.code)
		}
	}
}

// Two directories of one server share the preview port, and neither can
// read the other's files: a request from one's origin to the other's is
// cross-site, and a token is for one directory only.
func TestPreviewsApart(t *testing.T) {
	root, themes := newTestRepo(t)
	other := t.TempDir()
	writeFile(t, filepath.Join(other, "secret.txt"), []byte("secret"))
	site := NewSite(ServerOptions{ThemesDir: themes, PreviewPort: testPreviewPort})
	a, err := site.Open(DirOptions{Root: root, Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { a.Close() })
	b, err := site.Open(DirOptions{Root: other, Name: "b"})
	if err != nil {
		t.Fatal(err)
	}
	if a.previewID == b.previewID {
		t.Fatal("two directories share a name")
	}
	previewGet(t, b, http.MethodGet, "/secret.txt", withToken(b)).expect(t, http.StatusOK, "secret")
	previewGet(t, b, http.MethodGet, "/secret.txt", withToken(a)).expect(t, http.StatusNotFound)
	previewGet(t, b, http.MethodGet, "/secret.txt", withHeader("Sec-Fetch-Site", "cross-site")).expect(t, http.StatusNotFound)
	previewGet(t, a, http.MethodGet, "/secret.txt", withToken(a)).expect(t, http.StatusNotFound)

	// A directory closed is no longer served, and its name stays free
	b.Close()
	previewGet(t, b, http.MethodGet, "/secret.txt", withToken(b)).expect(t, http.StatusNotFound)
	if got := site.previewDir(httptest.NewRequest(http.MethodGet, "http://"+a.previewID+".localhost/", nil)); got != a {
		t.Error("closing one directory closed another")
	}
}

func TestPreviewID(t *testing.T) {
	id := previewID("/~/notes")
	if len(id) != 16 || id != previewID("/~/notes") || id == previewID("/~/notes2") {
		t.Errorf("previewID = %q", id)
	}
}

func newServerFor(t *testing.T, sopts ServerOptions, opts DirOptions) *Server {
	t.Helper()
	root, _ := newTestRepo(t)
	opts.Root, opts.Name = root, "repo"
	srv, err := New(sopts, opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv
}

func sameOrigin(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-origin") }

// from is a visit from a page of the main port at the path.
func from(path string) func(*http.Request) {
	return func(r *http.Request) {
		sameOrigin(r)
		r.Header.Set("Referer", "http://"+r.Host+path)
	}
}

func TestHTMLPage(t *testing.T) {
	srv, root := newPreviewServer(t)
	writeFile(t, filepath.Join(root, "old.htm"), []byte("<p>old</p>"))
	h := srv.Handler()
	origin := "http://" + srv.previewID + ".localhost:7000"
	iframe := `<iframe class="html-preview" src="` + origin + `/site/index.html?` + previewTokenParam + `=`
	on := withSettings(`{"htmlPreview":true}`)
	lan := func(r *http.Request) { r.Host = "192.168.1.20:6419" }
	for _, tt := range []struct {
		name    string
		target  string
		edit    []func(*http.Request)
		preview bool
	}{
		{"setting off", "/site/index.html", []func(*http.Request){from("/site/")}, false},
		{"setting on", "/site/index.html", []func(*http.Request){from("/site/"), on}, true},
		{"typed in", "/site/index.html", []func(*http.Request){withHeader("Sec-Fetch-Site", "none"), on}, true},
		{"plain wins", "/site/index.html?plain=1", []func(*http.Request){from("/site/index.html"), on}, false},
		{"asked for", "/site/index.html?preview=1", []func(*http.Request){from("/site/index.html")}, true},
		{"from the top", "/site/index.html?preview=1", []func(*http.Request){from("/")}, true},
		{"from another site", "/site/index.html?preview=1", []func(*http.Request){withHeader("Sec-Fetch-Site", "cross-site"), on}, false},
		{"no fetch metadata", "/site/index.html?preview=1", []func(*http.Request){on}, false},
		// A link with rel="noreferrer" tells not where it is from
		{"same origin, no referrer", "/site/index.html?preview=1", []func(*http.Request){sameOrigin, on}, false},
		{"from another machine", "/site/index.html?preview=1", []func(*http.Request){withHeader("Sec-Fetch-Site", "none"), on, lan}, false},
		{"at an address", "/site/index.html?preview=1", []func(*http.Request){withHeader("Sec-Fetch-Site", "none"), func(r *http.Request) { r.Host = "127.0.0.1:6419" }}, true},
	} {
		r := get(t, h, tt.target, tt.edit...)
		if got := strings.Contains(r.body, iframe); got != tt.preview {
			t.Errorf("%s: preview %v, want %v", tt.name, got, tt.preview)
		}
		if got := strings.Contains(r.header.Get("Content-Security-Policy"), "frame-src "+origin+";"); got != (tt.name != "from another machine") {
			t.Errorf("%s: CSP %q", tt.name, r.header.Get("Content-Security-Policy"))
		}
		if c := r.header.Values("Set-Cookie"); len(c) != 0 {
			t.Errorf("%s: cookies set: %q", tt.name, c)
		}
		kind := `data-kind="code"`
		if tt.preview {
			kind = `data-kind="html"`
		}
		r.expect(t, http.StatusOK, kind)
		if tt.name != "from another machine" {
			r.expect(t, http.StatusOK, `href="?preview=1"`, `href="?plain=1"`)
		}
	}
	r := get(t, h, "/site/index.html", from("/site/"), on)
	r.expect(t, http.StatusOK, `sandbox="allow-scripts allow-same-origin allow-forms allow-popups allow-modals"`)
	r.reject(t, "allow-top-navigation")
	// The URL in the iframe serves the preview
	m := regexp.MustCompile(`src="` + regexp.QuoteMeta(origin) + `(/site/index.html\?[^"]+)"`).FindStringSubmatch(r.body)
	if m == nil {
		t.Fatal("no preview URL")
	}
	previewGet(t, srv, http.MethodGet, html.UnescapeString(m[1]), withHeader("Sec-Fetch-Site", "cross-site")).expect(t, http.StatusOK, "style.css")
	get(t, h, "/old.htm", from("/"), on).expect(t, http.StatusOK, `data-kind="html"`)
	get(t, h, "/", sameOrigin).expect(t, http.StatusOK, `data-setting="htmlPreview"`)
	// Off from another machine, with why
	get(t, h, "/", lan, on).expect(t, http.StatusOK,
		`<div class="setting-reason">HTML previews show only on this machine, at localhost</div>`)
}

// A page of one directory of a server cannot get another's to run an HTML
// file: both are of one origin, so only the referrer tells them apart.
func TestHTMLPageFromAnotherDir(t *testing.T) {
	srv, _ := newPreviewServer(t)
	srv.base, srv.basePath = "/~/repo", "/~/repo"
	if err := srv.site.addDir(srv); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()
	for ref, preview := range map[string]bool{
		"/~/repo/":        true,
		"/~/repo":         true,
		"/~/repo/a/b.md":  true,
		"/":               true,
		"/~/other/x.html": false,
		"/~/repo2/x.html": false,
		"/_mini/changes":  false,
		// Escaped otherwise than gh-mini does
		"/%7e/repo/x.md": true,
	} {
		r := get(t, h, "/site/index.html?preview=1", from(ref))
		if got := strings.Contains(r.body, `data-kind="html"`); got != preview {
			t.Errorf("from %s: preview %v, want %v", ref, got, preview)
		}
	}
	r := get(t, h, "/site/index.html?preview=1", sameOrigin, func(r *http.Request) { r.Header.Set("Referer", "http://elsewhere.localhost:6419/~/repo/") })
	r.reject(t, `data-kind="html"`)
}

// A file of the directory is never a script or a worker of gh-mini's pages.
func TestNoScriptsFromDir(t *testing.T) {
	srv, _ := newPreviewServer(t)
	h := srv.Handler()
	for _, dest := range []string{"script", "worker", "sharedworker", "serviceworker"} {
		for _, target := range []string{"/site/app.js", "/site/app.js?raw", "/nope.js"} {
			if r := get(t, h, target, withHeader("Sec-Fetch-Dest", dest)); r.code != http.StatusNotFound || strings.Contains(r.body, "console.log") {
				t.Errorf("%s as %s: status %d", target, dest, r.code)
			}
		}
	}
	get(t, h, "/site/app.js", withHeader("Sec-Fetch-Dest", "empty")).expect(t, http.StatusOK, "console.log(1)")
	get(t, h, "/site/app.js?raw").expect(t, http.StatusOK, "console.log(1)")
}

// Without a preview server, HTML files are code with no switch.
func TestHTMLPageWithoutPreviews(t *testing.T) {
	srv := newServerFor(t, ServerOptions{}, DirOptions{})
	writeFile(t, filepath.Join(srv.opts.Root, "page.html"), []byte("<p>x</p>"))
	r := get(t, srv.Handler(), "/page.html?preview=1", sameOrigin)
	r.expect(t, http.StatusOK, `data-kind="code"`)
	r.reject(t, "html-preview", `href="?preview=1"`)

	// The setting is shown off, with why, whatever the viewer picked
	get(t, srv.Handler(), "/", withSettings(`{"htmlPreview":true}`)).expect(t, http.StatusOK,
		`<div class="setting-reason">HTML previews are off: gh-mini could not listen on a port for them</div>`,
		`<input type="checkbox" role="switch" data-setting="htmlPreview" aria-labelledby="mini.setting-htmlPreview" disabled>`)
}
