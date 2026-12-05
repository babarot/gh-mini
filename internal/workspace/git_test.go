package workspace

import (
	"path/filepath"
	"testing"
)

func TestGitLastCommit(t *testing.T) {
	dir := newRepo(t, "*.local\n", "a.md", "b*.md", "skip.local")
	write(t, filepath.Join(dir, "a.md"), "y\n")
	git(t, dir, "-c", "user.name=Ann", "-c", "user.email=a@example.com", "commit", "-q", "-am", "Change a\n\nbody")

	c := gitLastCommit(dir, "a.md")
	if c == nil || c.Author != "Ann" || c.Email != "a@example.com" || c.Subject != "Change a" || len(c.SHA) != 40 {
		t.Fatalf("a.md: got %+v", c)
	}
	if c.Pushed {
		t.Error("a.md: pushed without a remote")
	}
	if c := gitLastCommit(dir, "README.md"); c == nil || c.Subject != "init" {
		t.Errorf("README.md: got %+v, want init", c)
	}
	// Names are taken literally: as a pattern, a.md* would match a.md
	if c := gitLastCommit(dir, "a.md*"); c != nil {
		t.Errorf("a.md*: got %+v, want none", c)
	}
	if c := gitLastCommit(dir, "b*.md"); c == nil || c.Subject != "init" {
		t.Errorf("b*.md: got %+v, want init", c)
	}
	write(t, filepath.Join(dir, "new.md"), "x\n")
	for _, rel := range []string{"skip.local", "new.md"} {
		if c := gitLastCommit(dir, rel); c != nil {
			t.Errorf("%s: got %+v, want none", rel, c)
		}
	}
	if c := gitLastCommit(t.TempDir(), "a.md"); c != nil {
		t.Errorf("not a repository: got %+v", c)
	}

	git(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD~1")
	if c := gitLastCommit(dir, "a.md"); c.Pushed {
		t.Error("a.md: pushed before its commit was")
	}
	if c := gitLastCommit(dir, "README.md"); !c.Pushed {
		t.Error("README.md: not pushed")
	}
}

func TestParseGitHubRepo(t *testing.T) {
	for url, want := range map[string]string{
		"https://github.com/owner/name.git":           "owner/name",
		"https://github.com/owner/name":               "owner/name",
		"https://github.com/owner/name/":              "owner/name",
		"git@github.com:owner/name.git":               "owner/name",
		"ssh://git@github.com/owner/name.git":         "owner/name",
		"ssh://git@ssh.github.com:443/owner/name.git": "owner/name",
		"git@ssh.github.com:owner/name.git":           "owner/name",
		"https://user@github.com/owner/name.git":      "owner/name",
		"https://github.com/owner/name/tree/main.git": "owner/name",
		"https://gitlab.com/owner/name.git":           "",
		"https://github.company.com/owner/name.git":   "",
		"git@notgithub.com:owner/name.git":            "",
		"https://www.github.com/owner/name":           "owner/name",
		"https://gist.github.com/owner/0123abcd.git":  "",
		"https://gist.github.com/0123abcd.git":        "",
		"git@gist.github.com:0123abcd.git":            "",
		"ssh://git@gist.github.com/0123abcd.git":      "",
		"https://user@gist.github.com/owner/0123abcd": "",
		"https://github.com/owner":                    "",
		"https://github.com/":                         "",
		"":                                            "",
	} {
		if got := parseGitHubRepo(url); got != want {
			t.Errorf("parseGitHubRepo(%q) = %q, want %q", url, got, want)
		}
	}
}

func TestParseOrigin(t *testing.T) {
	for url, want := range map[string]Origin{
		"https://gist.github.com/0123abcd.git":            {Gist: "0123abcd"},
		"https://gist.github.com/0123abcd":                {Gist: "0123abcd"},
		"https://gist.github.com/0123abcd/":               {Gist: "0123abcd"},
		"https://gist.github.com/owner/0123abcd.git":      {Gist: "0123abcd", GistOwner: "owner"},
		"https://user@gist.github.com/owner/0123abcd.git": {Gist: "0123abcd", GistOwner: "owner"},
		"git@gist.github.com:0123abcd.git":                {Gist: "0123abcd"},
		"ssh://git@gist.github.com/0123abcd.git":          {Gist: "0123abcd"},
		"https://github.com/owner/name.git":               {Repo: "owner/name"},
		"ssh://git@ssh.github.com:443/owner/name.git":     {Repo: "owner/name"},
		// A gist on GitHub Enterprise, and hosts that only end alike
		"https://github.company.com/gist/0123abcd.git": {},
		"https://notgist.github.com/0123abcd.git":      {},
		"https://gist.github.com.example/0123abcd.git": {},
		// Not a gist's ID
		"https://gist.github.com/owner/name.git": {},
		"https://gist.github.com/":               {},
		"":                                       {},
	} {
		if got := parseOrigin(url); got != want {
			t.Errorf("parseOrigin(%q) = %+v, want %+v", url, got, want)
		}
	}
}

func TestGitOrigin(t *testing.T) {
	dir := newRepo(t, "")
	if got := gitOrigin(dir); got != (Origin{}) {
		t.Errorf("no origin: got %+v, want none", got)
	}
	if got := gitOrigin(t.TempDir()); got != (Origin{}) {
		t.Errorf("not a repository: got %+v, want none", got)
	}
	git(t, dir, "remote", "add", "origin", "git@github.com:owner/name.git")
	if got := gitOrigin(dir); got != (Origin{Repo: "owner/name"}) {
		t.Errorf("got %+v, want owner/name", got)
	}
	git(t, dir, "remote", "set-url", "origin", "https://gist.github.com/0123abcd.git")
	if got := gitOrigin(dir); got != (Origin{Gist: "0123abcd"}) {
		t.Errorf("got %+v, want the gist", got)
	}
}

func TestGitBranch(t *testing.T) {
	dir := newRepo(t, "")
	if got := gitBranch(dir); got != "main" {
		t.Errorf("got %q, want main", got)
	}
	git(t, dir, "switch", "-q", "-c", "feature/x")
	if got := gitBranch(dir); got != "feature/x" {
		t.Errorf("got %q, want feature/x", got)
	}
	git(t, dir, "switch", "-q", "--detach")
	if got, want := gitBranch(dir), gitOutput(dir, "rev-parse", "--short", "HEAD"); got != want || got == "" {
		t.Errorf("detached: got %q, want the commit %q", got, want)
	}
	if got := gitBranch(t.TempDir()); got != "" {
		t.Errorf("not a repository: got %q, want none", got)
	}
}

// A new repository is on a branch before its first commit.
func TestGitBranchUnborn(t *testing.T) {
	dir := newRepo(t, "")
	unborn := t.TempDir()
	git(t, unborn, "init", "-q", "-b", "trunk")
	if b := gitBranch(unborn); b != "trunk" {
		t.Errorf("no commits: %q, want trunk", b)
	}
	git(t, dir, "switch", "-q", "--orphan", "fresh")
	if b := gitBranch(dir); b != "fresh" {
		t.Errorf("orphan branch: %q, want fresh", b)
	}
}

func TestGitBranchDetached(t *testing.T) {
	dir := newRepo(t, "")
	if b := gitBranch(dir); b != "main" {
		t.Fatalf("branch = %q", b)
	}
	git(t, dir, "tag", "v1.0.0")
	git(t, dir, "checkout", "-q", "--detach")
	if b := gitBranch(dir); b != "v1.0.0" {
		t.Errorf("detached at a tag: %q", b)
	}
	git(t, dir, "tag", "-d", "v1.0.0")
	sha := gitOutput(dir, "rev-parse", "--short", "HEAD")
	if b := gitBranch(dir); b != sha || sha == "" {
		t.Errorf("detached: %q, want %q", b, sha)
	}
}

// A last commit kept is given again until the refs move, by a commit or a
// fetch.
func TestLastCommitKept(t *testing.T) {
	dir := newRepo(t, "", "a.md")
	w, err := Open(Options{Root: dir, Name: "x"})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for range 2 {
		if c := w.LastCommit("a.md"); c == nil || c.Subject != "init" || c.Pushed {
			t.Fatalf("a.md: got %+v", c)
		}
	}
	write(t, filepath.Join(dir, "a.md"), "y\n")
	git(t, dir, "-c", "user.name=Ann", "-c", "user.email=a@example.com", "commit", "-q", "-am", "Change a")
	if c := w.LastCommit("a.md"); c == nil || c.Subject != "Change a" {
		t.Errorf("a.md after a commit: got %+v", c)
	}
	git(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	if c := w.LastCommit("a.md"); c == nil || !c.Pushed {
		t.Errorf("a.md after a fetch: got %+v", c)
	}
	if c := w.LastCommit("new.md"); c != nil {
		t.Errorf("new.md: got %+v", c)
	}
}
