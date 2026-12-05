package server

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// newGistServer serves a gist's clone: notes.md and retry.sh pushed to the
// gist, todo.md committed but not pushed, draft.md untracked, a directory
// the gist cannot hold, and an ignored file.
func newGistServer(t *testing.T, url string) (root string, srv *Server) {
	t.Helper()
	isolateGit(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(base, "0123abcd")
	for name, body := range map[string]string{
		"notes.md":  "# Notes\n\n```mermaid\ngraph TD; A-->B\n```\n",
		"retry.sh":  "#!/bin/sh\nretry() { \"$@\"; }\n",
		"page.html": "<p>hi</p>\n",
	} {
		writeFile(t, filepath.Join(root, name), []byte(body))
	}
	git(t, root, "init", "-q", "-b", "main")
	// Ignored without a file of its own, which the gist would hold
	writeFile(t, filepath.Join(root, ".git/info/exclude"), []byte("*.local\n"))
	git(t, root, "remote", "add", "origin", url)
	commitAll(t, root, "first")
	git(t, root, "update-ref", "refs/remotes/origin/main", "HEAD")
	writeFile(t, filepath.Join(root, "todo.md"), []byte("# TODO\n"))
	writeFile(t, filepath.Join(root, "scripts/backup.sh"), []byte("cp -R \"$1\" \"$1.bak\"\n"))
	commitAll(t, root, "Add todo")
	writeFile(t, filepath.Join(root, "draft.md"), []byte("draft\n"))
	writeFile(t, filepath.Join(root, "skip.local"), []byte("local\n"))
	srv, err = New(ServerOptions{}, DirOptions{Root: root, Name: "0123abcd", Skip: []string{".git"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return root, srv
}

func TestGistRoot(t *testing.T) {
	_, srv := newGistServer(t, "https://gist.github.com/mika/0123abcd.git")
	r := get(t, srv.Handler(), "/")
	r.expect(t, 200,
		`data-gist="1"`,
		// Named by the owner and the first file, on the gist
		`<a class="owner" href="https://gist.github.com/mika">mika</a>`,
		`<title>mika / draft.md</title>`,
		`<span class="meta">3 files</span>`,
		`1 commit not pushed</span>`,
		`<a class="gist-open" href="https://gist.github.com/mika/0123abcd" data-gist-open>`,
		// Every file, in boxes, with the features their Markdown needs
		`<div class="box gist-file" id="file-retry-sh">`,
		`<a class="btn" href="https://gist.github.com/mika/0123abcd#file-retry-sh">Gist</a>`,
		`<div class="box gist-file s-U" id="file-draft-md">`,
		`<div class="box gist-file" id="file-page-html">`,
		`mermaid.min.js`,
		`<a class="gist-name" href="/scripts/">scripts/</a>`,
	)
	// The list's rows, past the top bar, which names the first file too
	list := response{body: r.body[strings.Index(r.body, `<table class="files">`):]}
	if !strings.Contains(list.row(t, "scripts"), `title="Gists hold no directories"`) {
		t.Errorf("scripts: %s", list.row(t, "scripts"))
	}
	if !strings.Contains(list.row(t, "todo.md"), `not on gist`) {
		t.Errorf("todo.md: %s", list.row(t, "todo.md"))
	}
	for _, name := range []string{"notes.md", "draft.md", "skip.local"} {
		if row := list.row(t, name); strings.Contains(row, "not on gist") {
			t.Errorf("%s: %s", name, row)
		}
	}
	// Not the README's box, not a branch, not a preview, not what git
	// ignores, and no Gist button for what the gist does not have
	r.reject(t, `class="box readme"`, `title="Current branch`, `<iframe`, `id="file-skip-local"`,
		`#file-todo-md">Gist`, `#file-draft-md">Gist`)
}

func TestGistFile(t *testing.T) {
	root, srv := newGistServer(t, "https://gist.github.com/0123abcd.git")
	h := srv.Handler()
	pushed := strings.TrimSpace(gitOut(t, root, "rev-parse", "HEAD~1"))
	r := get(t, h, "/retry.sh")
	r.expect(t, 200,
		// Without the owner, the gist's ID
		`<a class="commit-subject" href="https://gist.github.com/0123abcd/`+pushed+`">first</a>`,
		`<a class="btn" href="https://gist.github.com/0123abcd#file-retry-sh">Gist</a>`,
		`<strong>retry.sh</strong>`,
		`<title>retry.sh · draft.md</title>`,
	)
	// The first file names the gist, not a directory above the file
	r.reject(t, "not pushed", "not on gist", `class="owner" href`)
	if c := crumbs(r); strings.Contains(c, `href="/"`) {
		t.Errorf("crumbs: %s", c)
	}

	r = get(t, h, "/todo.md")
	r.expect(t, 200, `<span class="unpushed" title="The gist does not have it">not pushed</span>`,
		`<span class="commit-subject">Add todo</span>`, "not on gist")
	r.reject(t, "#file-todo-md")

	r = get(t, h, "/scripts/backup.sh")
	r.expect(t, 200, "not on gist")
	if c := crumbs(r); strings.Contains(c, `href="/"`) || !strings.Contains(c, `<a href="/scripts/">scripts</a>`) {
		t.Errorf("crumbs: %s", c)
	}

	// Untracked says so itself
	get(t, h, "/draft.md").reject(t, "not on gist", "not pushed")
}

// Before the gist's branch is fetched, nothing is told of what it has.
func TestGistUnknown(t *testing.T) {
	root, srv := newGistServer(t, "git@gist.github.com:0123abcd.git")
	git(t, root, "update-ref", "-d", "refs/remotes/origin/main")
	h := srv.Handler()
	r := get(t, h, "/")
	r.expect(t, 200, `<a class="gist-open" href="https://gist.github.com/0123abcd" data-gist-open>`)
	r.reject(t, "not on gist", "not pushed", " files</span>", "#file-retry-sh\">Gist")
	get(t, h, "/todo.md").reject(t, "not on gist", "not pushed")
}

// A repository on GitHub looks as it did.
func TestGistNotForRepository(t *testing.T) {
	_, srv := newGistServer(t, "https://github.com/mika/notes.git")
	h := srv.Handler()
	get(t, h, "/").reject(t, "data-gist", "gist-file", "Gists hold no directories", "not on gist")
	get(t, h, "/todo.md").reject(t, "not pushed", "not on gist")
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return string(out)
}

// crumbs is the page's path above its content.
func crumbs(r response) string {
	c := r.body[strings.Index(r.body, `<div class="crumbs">`):]
	return c[:strings.Index(c, "</div>")]
}

// The gist's details come from gh, asked once for a while, and the page
// leaves room for them while gh is there to ask.
func TestGistDetails(t *testing.T) {
	calls := stubGH(t, `{"owner": {"login": "mika"}, "description": "Shell helpers", "public": false, "history": []}`)
	_, srv := newGistServer(t, "https://gist.github.com/0123abcd.git")
	h := srv.Handler()
	for range 2 {
		get(t, h, "/_mini/api/gist").expect(t, 200, `{"owner":"mika","description":"Shell helpers","public":false}`)
	}
	if got := callsOf(t, calls); len(got) != 1 || got[0] != "api gists/0123abcd" {
		t.Errorf("gh ran as %q", got)
	}
	get(t, h, "/").expect(t, 200,
		`<p class="gist-desc" data-gist-desc>Loading gist details…</p>`,
		`<a class="owner" data-gist-owner hidden></a>`,
		`data-gist-secret`,
		`<span class="meta">1 revision</span>`)
}

// Without gh, or with gh not answering, there is nothing to wait for.
func TestGistDetailsNone(t *testing.T) {
	stubGH(t, "")
	_, srv := newGistServer(t, "https://gist.github.com/mika/0123abcd.git")
	h := srv.Handler()
	get(t, h, "/_mini/api/gist").expect(t, 204)
	// The owner is in the URL: no room is left for gh's
	get(t, h, "/").reject(t, "data-gist-owner")

	t.Setenv("PATH", t.TempDir())
	_, srv = newGistServer(t, "https://gist.github.com/0123abcd.git")
	get(t, srv.Handler(), "/_mini/api/gist").expect(t, 204)
	get(t, srv.Handler(), "/").reject(t, "data-gist-desc", "data-gist-owner", "data-gist-secret")

	// Nor outside a gist's clone
	stubGH(t, `{"owner": {"login": "mika"}}`)
	_, srv = newGistServer(t, "https://github.com/mika/notes.git")
	get(t, srv.Handler(), "/_mini/api/gist").expect(t, 204)
}
