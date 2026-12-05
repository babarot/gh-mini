package server

import (
	"context"
	"encoding/json"
	"html/template"
	"io/fs"
	"net/http"
	"os/exec"
	"sort"
	"strings"
	"unicode"

	"github.com/babarot/gh-mini/internal/markdown"
	"github.com/babarot/gh-mini/internal/workspace"
)

// gistView is what a page shows of the gist the directory is a clone of.
type gistView struct {
	ID string
	// Owner is the gist's owner when its URL names one.
	Owner string
	// URL is the gist's page on GitHub.
	URL string
	// Title is what names the gist, its first file, as GitHub names it.
	Title string
	// State is what the gist holds, nil when that cannot be known.
	State *workspace.GistState
	// Lookup is set when gh is there to tell the gist's owner, description
	// and whether it is secret, which the page asks for once shown.
	Lookup bool
}

// gistURL is the page of a gist on GitHub, under its owner when known.
func gistURL(o workspace.Origin) string {
	if o.GistOwner != "" {
		return "https://gist.github.com/" + o.GistOwner + "/" + o.Gist
	}
	return "https://gist.github.com/" + o.Gist
}

// gistAnchor is where a file is on a gist's page, as file-retry-sh for
// retry.sh.
func gistAnchor(name string) string {
	var b strings.Builder
	b.WriteString("file-")
	for _, r := range strings.ToLower(name) {
		if r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// newGistView tells the gist, or nil when the directory is no gist's
// clone.
func (s *Server) newGistView(snap *workspace.Snapshot) *gistView {
	o := s.ws.Origin()
	if o.Gist == "" {
		return nil
	}
	v := &gistView{ID: o.Gist, Owner: o.GistOwner, URL: gistURL(o), Title: s.opts.Name, State: s.ws.Gist(), Lookup: s.site.gh != ""}
	if names := s.gistFiles(snap); len(names) > 0 {
		v.Title = names[0]
	}
	return v
}

// gistFiles are the files at the top a gist can hold, in the order the
// directory's page lists them: not directories, and not what git ignores.
func (s *Server) gistFiles(snap *workspace.Snapshot) []string {
	dirents, err := fs.ReadDir(s.ws.FS().FS(), ".")
	if err != nil {
		return nil
	}
	var names []string
	for _, d := range dirents {
		name := d.Name()
		if s.ws.Skipped(name) || snap.Ignored(name) {
			continue
		}
		if info, err := s.ws.FS().Stat(name); err != nil || info.IsDir() {
			continue
		}
		names = append(names, name)
	}
	sort.SliceStable(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	return names
}

// has tells a file the gist is known to have.
func (g *gistView) has(rel string) bool {
	return g != nil && g.State != nil && g.State.Files[rel]
}

// missing tells a file the gist is known not to have, as of the last
// fetch or push.
func (g *gistView) missing(rel string) bool {
	return g != nil && g.State != nil && !g.State.Files[rel]
}

// gistRoot is what the top of a gist's clone shows after its files: every
// file one after another, and the directories the gist cannot hold.
type gistRoot struct {
	// Files counts the files on the gist, and Unpushed the commits not
	// pushed to it; Known is set when those could be read.
	Files     int
	Unpushed  int
	Revisions int
	Known     bool
	Boxes     []gistBox
	// More counts the files left out once the boxes grew too large.
	More int
	Dirs []string
}

// gistBox is one file shown on the top page, as its own page shows it.
type gistBox struct {
	Name string
	// Anchor is where the box is on the page, as on the gist's
	Anchor string
	Href   string
	// Kind is markdown, code, image or binary.
	Kind    string
	Content template.HTML
	Lines   int
	Size    string
	Notice  string
	// GistURL is the file on the gist, when the gist has it.
	GistURL   string
	Missing   bool
	Untracked bool
}

// maxGistBoxes bounds the size of the files shown one after another; the
// rest are left to the list. Gists hold a few small files, so this is
// about keeping the page light when one does not.
const maxGistBoxes = maxRender

// newGistRoot builds what the top page of a gist's clone shows of its
// entries, marked on the way, and the Markdown features its boxes need.
func (s *Server) newGistRoot(g *gistView, entries []entry) (*gistRoot, markdown.Features) {
	v := &gistRoot{}
	if g.State != nil {
		v.Known, v.Files, v.Unpushed, v.Revisions = true, len(g.State.Files), g.State.Unpushed, g.State.Revisions
	}
	var f markdown.Features
	var total int64
	for i := range entries {
		e := &entries[i]
		if e.Ignored || e.Gone {
			continue
		}
		untracked := e.Status != nil && e.Status.Letter == "U"
		if e.Dir {
			e.Pill, e.PillTitle = "can't push", "Gists hold no directories"
			v.Dirs = append(v.Dirs, e.Name)
			continue
		}
		missing := !untracked && g.missing(e.Name)
		if missing {
			e.Pill, e.PillTitle = "not on gist", "Committed, not pushed to the gist yet"
		}
		info, err := s.ws.FS().Stat(e.Name)
		if err != nil {
			continue
		}
		if total+info.Size() > maxGistBoxes && len(v.Boxes) > 0 {
			v.More++
			continue
		}
		total += info.Size()
		b := gistBox{Name: e.Name, Anchor: gistAnchor(e.Name), Href: e.Href, Size: humanSize(info.Size()), Missing: missing, Untracked: untracked}
		if g.has(e.Name) {
			b.GistURL = g.URL + "#" + gistAnchor(e.Name)
		}
		bf := s.fillGistBox(&b, info)
		f.Mermaid = f.Mermaid || bf.Mermaid
		f.Math = f.Math || bf.Math
		v.Boxes = append(v.Boxes, b)
	}
	return v, f
}

// fillGistBox renders a file as its page does, but for HTML, which is
// shown as code: previews load from another port with a cookie of their
// own, and one page of them would mix up those.
func (s *Server) fillGistBox(b *gistBox, info fs.FileInfo) markdown.Features {
	var f markdown.Features
	b.Kind = "binary"
	switch {
	case !info.Mode().IsRegular(), info.Size() > maxRender:
	case isImage(b.Name):
		b.Kind = "image"
	default:
		src, err := s.ws.FS().ReadFile(b.Name)
		if err != nil {
			return f
		}
		text, notice, ok := decodeText(src)
		if !ok {
			return f
		}
		b.Notice, b.Lines = notice, countLines(text)
		if isMarkdown(b.Name) {
			if b.Content, f, err = s.renderMarkdownFile(b.Name, info, text); err == nil {
				b.Kind = "markdown"
			}
			return f
		}
		highlight := len(text) <= maxHighlight
		if b.Content, err = s.renderCodeFile(b.Name, info, text, highlight); err == nil {
			b.Kind = "code"
		}
	}
	return f
}

// gistTitle names the page's gist in the top bar and the tab: its owner
// when known, and its first file.
func gistTitle(g *gistView) string {
	if g.Owner != "" {
		return g.Owner + " / " + g.Title
	}
	return g.Title
}

// gistDetails is what only GitHub knows of a gist, as gh tells it.
type gistDetails struct {
	Owner       string `json:"owner"`
	Description string `json:"description"`
	Public      bool   `json:"public"`
}

// ghGist asks gh for a gist's details, or nil: gh not signed in, GitHub not
// reached, or no such gist.
func ghGist(gh, id string) *gistDetails {
	ctx, cancel := context.WithTimeout(context.Background(), prTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, gh, "api", "gists/"+id).Output()
	if err != nil {
		return nil
	}
	var v struct {
		Owner struct {
			Login string
		}
		Description string
		Public      bool
	}
	if json.Unmarshal(out, &v) != nil || v.Owner.Login == "" {
		return nil
	}
	return &gistDetails{Owner: v.Owner.Login, Description: v.Description, Public: v.Public}
}

// serveGist serves the gist's details as JSON, or nothing: without gh, gh
// not signed in or offline, or outside a gist's clone. The page asks for
// them once shown, as gh may take a while.
func (s *Server) serveGist(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := s.ws.Origin().Gist
	if s.site.gh == "" || id == "" {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	d := s.gists.get(id, func() *gistDetails { return ghGist(s.site.gh, id) })
	if d == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(d)
}
