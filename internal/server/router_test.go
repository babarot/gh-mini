package server

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckKey(t *testing.T) {
	home := "/home/user"
	for root, ok := range map[string]bool{
		"/home/user":       true,
		"/home/user/notes": true,
		"/home/user/~":     true,
		"/srv/notes":       true,
		"/~x/notes":        true,
		"/_minis":          true,
		"/":                false,
		"/~":               false,
		"/~/src":           false,
		"/_mini":           false,
		"/_mini/x":         false,
	} {
		err := checkKey(root, home)
		if (err == nil) != ok || (err != nil && !errors.Is(err, errReserved)) {
			t.Errorf("checkKey(%q) = %v", root, err)
		}
	}
}

// newRouted serves directories through one site's router, by their names
// under one temporary directory, made as the files list them.
func newRouted(t *testing.T, files map[string]string, dirs ...string) (http.Handler, map[string]*Server) {
	t.Helper()
	isolateGit(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		writeFile(t, filepath.Join(base, filepath.FromSlash(name)), []byte(body))
	}
	site := NewSite(ServerOptions{ThemesDir: filepath.Join(base, "themes")})
	out := map[string]*Server{}
	for _, d := range dirs {
		s, err := site.Open(DirOptions{Root: filepath.Join(base, filepath.FromSlash(d)), Name: filepath.Base(d)})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		out[d] = s
	}
	return site.Handler(), out
}

func TestRouter(t *testing.T) {
	h, dirs := newRouted(t, map[string]string{
		"a/x.md":           "# A x\n",
		"a/sub/s.md":       "# A sub\n",
		"a/b/y.md":         "# B y\n",
		"c d/z.md":         "# CD z\n",
		"J's (old) あ/w.md": "# J w\n",
		"a/docs/guide.md":  "# Guide\n",
	}, "a", "a/b", "c d", "J's (old) あ")
	a, b, cd := dirs["a"].base, dirs["a/b"].base, dirs["c d"].base
	if !strings.HasSuffix(cd, "/c%20d") {
		t.Fatalf("key of a directory with a space: %q", cd)
	}

	get(t, h, a+"/x.md").expect(t, http.StatusOK, "A x", `data-base="`+a+`"`)
	// The longest key wins: a directory served inside another hides it
	get(t, h, b+"/y.md").expect(t, http.StatusOK, "B y", `data-base="`+b+`"`)
	get(t, h, cd+"/z.md").expect(t, http.StatusOK, "CD z")
	// An escaped name is still the directory served inside the other
	bName := strings.TrimPrefix(b, a+"/")
	get(t, h, a+"/"+strings.ReplaceAll(bName, "b", "%62")+"/y.md").expect(t, http.StatusOK, "B y", `data-base="`+b+`"`)
	// A path escaped otherwise than gh-mini does, as a browser leaves '
	// and ( and may give hex digits in lower case, is the same path
	j := dirs["J's (old) あ"].base
	other := strings.NewReplacer("%27", "'", "%28", "(", "%29", ")", "%E3%81%82", "%e3%81%82").Replace(j)
	if other == j {
		t.Fatalf("key %q escapes nothing to test", j)
	}
	get(t, h, other+"/w.md").expect(t, http.StatusOK, "J w")
	if r := get(t, h, other); r.header.Get("Location") != j+"/" {
		t.Errorf("redirect to %q, want %q", r.header.Get("Location"), j+"/")
	}
	get(t, h, a+"/_mini/api/tree").expect(t, http.StatusOK, `"x.md"`)

	for target, want := range map[string]string{
		a:                    a + "/",
		a + "?plain=1":       a + "/?plain=1",
		a + "/sub":           a + "/sub/",
		a + "/sub/../x.md":   a + "/x.md",
		a + "//x.md":         a + "/x.md",
		a + "/x.md/":         a + "/x.md",
		b + "/../docs/guide": a + "/docs/guide",
		// Escaped, the dots and slash are still a way up, to the directory
		// the path then is in
		b + "/..%2Fdocs/guide":   a + "/docs/guide",
		b + "/%2e%2e/docs/guide": a + "/docs/guide",
	} {
		// 301 from the directory, 307 from the mux cleaning the path
		if r := get(t, h, target); (r.code != http.StatusMovedPermanently && r.code != http.StatusTemporaryRedirect) || r.header.Get("Location") != want {
			t.Errorf("%s: status %d to %q, want %q", target, r.code, r.header.Get("Location"), want)
		}
	}

	// The top lists the directories, to this machine only
	r := get(t, h, "/")
	r.expect(t, http.StatusOK, `href="`+a+`/"`, `href="`+b+`/"`, `href="`+cd+`/"`)
	lan := func(r *http.Request) { r.Host = "192.168.1.20:6419" }
	r = get(t, h, "/", lan)
	r.expect(t, http.StatusOK, "listed on this machine only")
	r.reject(t, a+"/")
	// The name is what any client may send
	r = get(t, h, "/", func(r *http.Request) { r.RemoteAddr = "192.168.1.30:50000" })
	r.expect(t, http.StatusOK, "listed on this machine only")
	r.reject(t, a+"/")

	for _, target := range []string{"/nope", "/nope/x.md", a + "x/x.md", "/_mini/control/ping", "/_mini/api/tree"} {
		get(t, h, target).expect(t, http.StatusNotFound, "serves nothing at this path")
	}
	get(t, h, "/nope", lan).reject(t, a+"/")

	// The site's own files are at the top
	get(t, h, "/_mini/theme/github.css").expect(t, http.StatusOK)
	get(t, h, "/"+strings.TrimPrefix(dirs["a"].site.static.prefix(), "/")+"/assets/app.css").expect(t, http.StatusOK)

	// A directory closed is no longer served, but for what another shows
	dirs["a/b"].Close()
	get(t, h, b+"/y.md").expect(t, http.StatusOK, "B y", `data-base="`+a+`"`)
	r = get(t, h, "/")
	r.reject(t, `href="`+b+`/"`)
}

// A page of a directory served inside another is not one of the outer
// one's: it cannot get the outer one to run an HTML file.
func TestHTMLPreviewFromInnerDir(t *testing.T) {
	isolateGit(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(base, "a", "p.html"), []byte("<p>p</p>"))
	writeFile(t, filepath.Join(base, "a", "in", "r.md"), []byte("# R\n"))
	site := NewSite(ServerOptions{ThemesDir: filepath.Join(base, "themes"), PreviewPort: testPreviewPort})
	outer, err := site.Open(DirOptions{Root: filepath.Join(base, "a"), Name: "a"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { outer.Close() })
	inner, err := site.Open(DirOptions{Root: filepath.Join(base, "a", "in"), Name: "in"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { inner.Close() })
	h := site.Handler()
	for ref, preview := range map[string]bool{
		outer.base + "/":       true,
		outer.base + "/x.md":   true,
		"/":                    true,
		inner.base + "/r.md":   false,
		inner.base + "/../in/": false,
	} {
		r := get(t, h, outer.base+"/p.html?preview=1", from(ref))
		if got := strings.Contains(r.body, `data-kind="html"`); got != preview {
			t.Errorf("from %s: preview %v, want %v", ref, got, preview)
		}
	}
}

func TestOpenRefuses(t *testing.T) {
	_, dirs := newRouted(t, map[string]string{"a/x.md": "x"}, "a")
	site := dirs["a"].site
	if _, err := site.Open(DirOptions{Root: dirs["a"].opts.Root, Name: "a"}); err == nil {
		t.Error("a directory served twice")
	}
	// The one serving it keeps its previews
	if got := site.previewDir(httptest.NewRequest(http.MethodGet, "http://"+dirs["a"].previewID+".localhost/", nil)); got != dirs["a"] {
		t.Error("opening a directory again took the previews of the one serving it")
	}
	if _, err := site.Open(DirOptions{Root: "/", Name: "root"}); !errors.Is(err, errReserved) {
		t.Errorf("the root of the file system: %v", err)
	}
}
