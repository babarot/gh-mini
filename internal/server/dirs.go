package server

import (
	"cmp"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
)

// switchDir is a directory the switcher in the top bar offers to go to.
type switchDir struct {
	// Name is what the page's top bar shows of it: the GitHub repository,
	// "owner/name", a gist's title, or the directory's name
	Name string `json:"name"`
	// Kind is repo, gist or dir, which tells its icon
	Kind string `json:"kind"`
	// Path is where it is, with ~ for the home directory
	Path string `json:"path"`
	// Href is its page, and Key the key its pages have, which tells the
	// one the switcher is opened on
	Href string `json:"href"`
	Key  string `json:"key"`
	// Branch is its branch, "" for a gist
	Branch string `json:"branch,omitempty"`
}

// switchDirs are the directories the site serves, by name.
func (site *Site) switchDirs() []switchDir {
	var out []switchDir
	for _, s := range site.Dirs() {
		snap := s.ws.Snapshot()
		d := switchDir{Name: s.ws.Repo(), Kind: "repo", Path: s.serving, Href: s.base + "/", Key: s.key, Branch: snap.Branch}
		if g := s.newGistView(snap); g != nil {
			d.Name, d.Kind, d.Branch = gistTitle(g), "gist", ""
		} else if d.Name == "" {
			d.Name, d.Kind = s.opts.Name, "dir"
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b switchDir) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Path, b.Path))
	})
	return out
}

// serveDirs tells the switcher the directories served, to a page on this
// machine only, as the list at / is shown.
func (site *Site) serveDirs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !fromThisMachine(r) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	dirs := site.switchDirs()
	if dirs == nil {
		dirs = []switchDir{}
	}
	_ = json.NewEncoder(w).Encode(dirs)
}
