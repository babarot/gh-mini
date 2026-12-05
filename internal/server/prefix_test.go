package server

import (
	"net/http"
	"path/filepath"
	"testing"
)

func TestDirPrefix(t *testing.T) {
	home := filepath.FromSlash("/home/me")
	for _, tt := range []struct{ root, want string }{
		{"/home/me/src/github.com/me/repo", "/~/src/github.com/me/repo"},
		{"/home/me", "/~"},
		{"/home/me/a b/100%", "/~/a%20b/100%25"},
		{"/home/meet", "/home/meet"},
		{"/tmp/scratch", "/tmp/scratch"},
		{"/", ""},
	} {
		if got := dirPrefix(filepath.FromSlash(tt.root), home); got != tt.want {
			t.Errorf("dirPrefix(%q) = %q, want %q", tt.root, got, tt.want)
		}
	}
}

// TestHandlerBase serves a directory under a base, as a server holding more
// than one directory does, and checks that every URL a page gives for the
// directory is under it, while the server's own files and the preview are
// not.
func TestHandlerBase(t *testing.T) {
	root, themes := newTestRepo(t)
	writeFile(t, filepath.Join(root, "docs", "links.md"), []byte("[top](/README.md) [guide](guide.md) [far](//example.com/x) ![img](/img.png)\n\n<a href=\"/docs/\">docs</a>\n"))
	writeFile(t, filepath.Join(root, "site", "index.html"), []byte("<p>hi</p>"))
	site := NewSite(ServerOptions{ThemesDir: themes, PreviewPort: 7000})
	srv, err := site.openAt("/~/repo", DirOptions{Root: root, Name: "repo", Skip: []string{".git"}, Reload: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	if err := site.addDir(srv); err != nil {
		t.Fatal(err)
	}
	h := srv.Handler()

	get(t, h, "/docs/").expect(t, http.StatusOK,
		`data-key="`+dirPrefix(root, homeDir())+`" data-base="/~/repo"`,
		`<a href="/~/repo/">repo</a>`,
		`href="/~/repo/docs/guide.md"`,
		`href="/~/repo/_mini/changes"`,
		`href="/_mini/theme/`,
		`/_mini/static/`)

	get(t, h, "/docs/links.md").expect(t, http.StatusOK,
		`<a href="/~/repo/README.md">top</a>`,
		`<a href="guide.md">guide</a>`,
		`<a href="//example.com/x">far</a>`,
		`src="/~/repo/img.png"`,
		`<a href="/~/repo/docs/">docs</a>`)

	if r := get(t, h, "/docs"); r.header.Get("Location") != "/~/repo/docs/" {
		t.Errorf("redirect to %q, want /~/repo/docs/", r.header.Get("Location"))
	}
	if r := get(t, h, "/main.go/"); r.header.Get("Location") != "/~/repo/main.go" {
		t.Errorf("redirect to %q, want /~/repo/main.go", r.header.Get("Location"))
	}

	// The preview is served from the root of an origin of its own
	get(t, h, "/site/index.html", withSettings(`{"htmlPreview":true}`), from("/~/repo/site/")).expect(t, http.StatusOK,
		`src="http://`+srv.previewID+`.localhost:7000/site/index.html?`)
}
