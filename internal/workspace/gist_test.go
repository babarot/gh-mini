package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

// newGist makes a clone of a gist: a repository whose origin is a gist,
// with a bare repository at the gist's URL so that it can be pushed to.
func newGist(t *testing.T, files ...string) string {
	t.Helper()
	dir := newRepo(t, "", files...)
	bare := t.TempDir()
	git(t, bare, "init", "-q", "--bare")
	git(t, dir, "remote", "add", "origin", "https://gist.github.com/0123abcd.git")
	// Pushes to the gist go to the bare repository; remote get-url, which
	// insteadOf would rewrite, still gives the gist
	git(t, dir, "config", "url."+bare+".pushInsteadOf", "https://gist.github.com/0123abcd.git")
	git(t, dir, "push", "-q", "-u", "origin", "main")
	return dir
}

func openGist(t *testing.T, root string) *Workspace {
	t.Helper()
	w, err := Open(Options{Root: root, Name: "x"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	return w
}

func TestGist(t *testing.T) {
	dir := newGist(t, "a.md")
	w := openGist(t, dir)
	if got := w.Origin(); got != (Origin{Gist: "0123abcd"}) {
		t.Fatalf("origin: %+v", got)
	}
	if w.Repo() != "" {
		t.Errorf("repo: %q, want none", w.Repo())
	}
	s := w.Gist()
	if s == nil || !s.Files["a.md"] || !s.Files["README.md"] || len(s.Files) != 2 || s.Unpushed != 0 || s.Revisions != 1 {
		t.Fatalf("pushed: %+v", s)
	}

	commit(t, dir, "b.md", "b\n")
	commit(t, dir, "a.md", "y\n")
	if s := w.Gist(); s == nil || s.Files["b.md"] || s.Unpushed != 2 {
		t.Errorf("two commits not pushed: %+v", s)
	}
	git(t, dir, "push", "-q")
	if s := w.Gist(); s == nil || !s.Files["b.md"] || s.Unpushed != 0 || s.Revisions != 3 {
		t.Errorf("after the push: %+v", s)
	}

	// Without an upstream, against the base
	commit(t, dir, "c.md", "c\n")
	git(t, dir, "branch", "-q", "--unset-upstream")
	if s := w.Gist(); s == nil || s.Unpushed != 1 {
		t.Errorf("no upstream: %+v", s)
	}
	git(t, dir, "checkout", "-q", "--detach")
	if s := w.Gist(); s == nil || s.Unpushed != 1 {
		t.Errorf("detached: %+v", s)
	}
}

// What cannot be known is not told: without the gist's branch, or with a
// history apart from it, there is no state.
func TestGistUnknown(t *testing.T) {
	dir := newRepo(t, "")
	git(t, dir, "remote", "add", "origin", "https://gist.github.com/0123abcd.git")
	w := openGist(t, dir)
	if w.Origin().Gist != "0123abcd" {
		t.Fatalf("origin: %+v", w.Origin())
	}
	if s := w.Gist(); s != nil {
		t.Errorf("never fetched: %+v", s)
	}
	git(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	if s := w.Gist(); s == nil {
		t.Error("fetched: no state")
	}
	git(t, dir, "switch", "-q", "--orphan", "apart")
	commit(t, dir, "x.md", "x\n")
	if s := w.Gist(); s != nil {
		t.Errorf("history apart: %+v", s)
	}
}

// Changes off still tell what the gist holds.
func TestGistNoStatus(t *testing.T) {
	dir := newGist(t)
	w, err := Open(Options{Root: dir, Name: "x", NoStatus: true})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if s := w.Gist(); s == nil || !s.Files["README.md"] {
		t.Errorf("changes off: %+v", s)
	}
}

// Below the top of a gist's clone is nothing a gist holds, so it is not
// shown as one.
func TestGistBelowTop(t *testing.T) {
	dir := newGist(t)
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	w := openGist(t, sub)
	if got := w.Origin(); got != (Origin{}) {
		t.Errorf("origin: %+v, want none", got)
	}
	if s := w.Gist(); s != nil {
		t.Errorf("state: %+v", s)
	}
}

// A repository on GitHub has no gist state.
func TestGistRepository(t *testing.T) {
	dir := newRepo(t, "")
	git(t, dir, "remote", "add", "origin", "git@github.com:owner/name.git")
	git(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	w := openGist(t, dir)
	if w.Origin() != (Origin{Repo: "owner/name"}) || w.Gist() != nil {
		t.Errorf("origin %+v, state %+v", w.Origin(), w.Gist())
	}
}
