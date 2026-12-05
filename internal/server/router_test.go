package server

import (
	"errors"
	"net/http"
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
		"a/x.md":          "# A x\n",
		"a/sub/s.md":      "# A sub\n",
		"a/b/y.md":        "# B y\n",
		"c d/z.md":        "# CD z\n",
		"a/docs/guide.md": "# Guide\n",
	}, "a", "a/b", "c d")
	a, b, cd := dirs["a"].base, dirs["a/b"].base, dirs["c d"].base
	if !strings.HasSuffix(cd, "/c%20d") {
		t.Fatalf("key of a directory with a space: %q", cd)
	}

	get(t, h, a+"/x.md").expect(t, http.StatusOK, "A x", `data-base="`+a+`"`)
	// The longest key wins: a directory served inside another hides it
	get(t, h, b+"/y.md").expect(t, http.StatusOK, "B y", `data-base="`+b+`"`)
	get(t, h, cd+"/z.md").expect(t, http.StatusOK, "CD z")
	get(t, h, a+"/_mini/api/tree").expect(t, http.StatusOK, `"x.md"`)

	for target, want := range map[string]string{
		a:                    a + "/",
		a + "?plain=1":       a + "/?plain=1",
		a + "/sub":           a + "/sub/",
		a + "/sub/../x.md":   a + "/x.md",
		a + "//x.md":         a + "/x.md",
		a + "/x.md/":         a + "/x.md",
		b + "/../docs/guide": a + "/docs/guide",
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

func TestOpenRefuses(t *testing.T) {
	_, dirs := newRouted(t, map[string]string{"a/x.md": "x"}, "a")
	site := dirs["a"].site
	if _, err := site.Open(DirOptions{Root: dirs["a"].opts.Root, Name: "a"}); err == nil {
		t.Error("a directory served twice")
	}
	if _, err := site.Open(DirOptions{Root: "/", Name: "root"}); !errors.Is(err, errReserved) {
		t.Errorf("the root of the file system: %v", err)
	}
}
