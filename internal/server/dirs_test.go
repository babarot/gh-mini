package server

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// The switcher is told the directories served, by name, with what tells
// them apart, and only on this machine.
func TestSwitchDirs(t *testing.T) {
	isolateGit(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(base, "widgets")
	writeFile(t, filepath.Join(repo, "README.md"), []byte("# widgets\n"))
	git(t, repo, "init", "-q", "-b", "trunk")
	git(t, repo, "remote", "add", "origin", "https://github.com/example/widgets.git")
	commitAll(t, repo, "first")
	gist := filepath.Join(base, "0123abcd")
	writeFile(t, filepath.Join(gist, "checklist.md"), []byte("# Checklist\n"))
	git(t, gist, "init", "-q", "-b", "main")
	git(t, gist, "remote", "add", "origin", "https://gist.github.com/0123abcd.git")
	commitAll(t, gist, "first")
	for _, d := range []string{"zeta", "Alpha"} {
		writeFile(t, filepath.Join(base, d, "a.md"), []byte("# A\n"))
	}

	site := NewSite(ServerOptions{ThemesDir: filepath.Join(base, "themes")})
	srvs := map[string]*Server{}
	for _, d := range []string{"zeta", "widgets", "0123abcd", "Alpha"} {
		s, err := site.Open(DirOptions{Root: filepath.Join(base, d), Name: d})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.Close() })
		srvs[d] = s
	}
	page := srvs["zeta"].Base() + "/"
	h := site.Handler()

	res := get(t, h, "/_mini/dirs")
	if res.code != http.StatusOK || res.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("GET /_mini/dirs: %d %v", res.code, res.header)
	}
	var got []switchDir
	if err := json.Unmarshal([]byte(res.body), &got); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range got {
		names = append(names, d.Kind+":"+d.Name)
	}
	if want := "dir:Alpha,gist:checklist.md,repo:example/widgets,dir:zeta"; strings.Join(names, ",") != want {
		t.Errorf("got %s, want %s", strings.Join(names, ","), want)
	}
	for _, d := range got {
		if d.Href != d.Key+"/" || !strings.HasSuffix(d.Path, filepath.Base(d.Key)) {
			t.Errorf("%s: href %s, key %s, path %s", d.Name, d.Href, d.Key, d.Path)
		}
		if (d.Name == "example/widgets") != (d.Branch == "trunk") || d.Kind == "gist" && d.Branch != "" {
			t.Errorf("%s: branch %q", d.Name, d.Branch)
		}
	}

	// Another machine is not told the paths of the directories, nor
	// offered the switcher
	for name, edit := range map[string]func(*http.Request){
		"from another machine": func(r *http.Request) { r.RemoteAddr = "192.168.1.5:50000" },
		"at another name":      func(r *http.Request) { r.Host = "192.168.1.2" },
	} {
		if res := get(t, h, "/_mini/dirs", edit); res.code != http.StatusNotFound {
			t.Errorf("%s: %d", name, res.code)
		}
		if res := get(t, h, page, edit); strings.Contains(res.body, "mini.dirs-open") {
			t.Errorf("%s: the page offers the switcher", name)
		}
	}
	if res := get(t, h, page); !strings.Contains(res.body, `id="mini.dirs-open"`) || !strings.Contains(res.body, `id="mini.dirs-palette"`) {
		t.Error("the page on this machine does not offer the switcher")
	}
}
