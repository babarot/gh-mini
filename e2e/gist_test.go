package e2e

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A gist's clone marks what the gist does not have, and a push, which
// changes no file, reloads its pages so that the marks go.
func TestGistPush(t *testing.T) {
	// Not GitHub, for a gist that is not there
	stubGH(t, "")
	a := newRepoApp(t, map[string]string{"a.md": "# A\n"}, func(a *app) {
		a.git("remote", "add", "origin", "https://gist.github.com/0123abcd.git")
		a.git("update-ref", "refs/remotes/origin/main", "HEAD")
		a.write("b.md", "# B\n")
		a.git("add", "-A")
		a.git("commit", "-q", "-m", "b")
	})
	ctx := tab(t)
	open(t, ctx, a.URL("/"))
	subscribed(t, ctx)
	waitFor(t, ctx, `document.body.dataset.gist === "1" && document.querySelector(".gist-info .unpushed")?.textContent === "1 commit not pushed"`)
	waitFor(t, ctx, `document.querySelectorAll(".gist-file").length === 2 && document.body.textContent.includes("not on gist")`)

	// As a push moves origin's main up to HEAD
	a.git("update-ref", "refs/remotes/origin/main", "HEAD")
	waitFor(t, ctx, `document.querySelector(".gist-info") !== null && document.querySelector(".gist-info .unpushed") === null && !document.body.textContent.includes("not on gist")`)

	open(t, ctx, a.URL("/b.md"))
	subscribed(t, ctx)
	waitFor(t, ctx, `document.querySelector(".commit a.commit-subject")?.href.startsWith("https://gist.github.com/0123abcd/")`)
}

// stubGH puts a gh first on PATH that answers with out, or fails when out
// is empty.
func stubGH(t *testing.T, out string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("a shell script for gh")
	}
	dir := t.TempDir()
	answer := filepath.Join(dir, "answer")
	if err := os.WriteFile(answer, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\n[ -s '" + answer + "' ] || exit 1\ncat '" + answer + "'\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func newGistApp(t *testing.T) *app {
	t.Helper()
	return newRepoApp(t, map[string]string{"a.md": "# A\n"}, func(a *app) {
		a.git("remote", "add", "origin", "https://gist.github.com/0123abcd.git")
		a.git("update-ref", "refs/remotes/origin/main", "HEAD")
	})
}

// What only GitHub knows fills the page once gh tells it.
func TestGistDetails(t *testing.T) {
	stubGH(t, `{"owner": {"login": "mika"}, "description": "Shell helpers", "public": false}`)
	a := newGistApp(t)
	ctx := tab(t)
	open(t, ctx, a.URL("/"))
	waitFor(t, ctx, `document.querySelector("[data-gist-desc]")?.textContent === "Shell helpers"`)
	waitFor(t, ctx, `document.querySelector(".repo .owner")?.textContent === "mika" && (`+shown+`)(".repo .owner")`)
	waitFor(t, ctx, `(`+shown+`)("[data-gist-secret]")`)
	waitFor(t, ctx, `document.querySelector("[data-gist-open]").href === "https://gist.github.com/mika/0123abcd"`)
}

// A public gist with no description shows neither.
func TestGistDetailsEmpty(t *testing.T) {
	stubGH(t, `{"owner": {"login": "mika"}, "description": "", "public": true}`)
	a := newGistApp(t)
	ctx := tab(t)
	open(t, ctx, a.URL("/"))
	waitFor(t, ctx, `document.querySelector("[data-gist-desc]") === null && (`+shown+`)(".repo .owner")`)
	if eval[bool](t, ctx, `(`+shown+`)("[data-gist-secret]")`) {
		t.Error("a public gist is marked secret")
	}
}

// When gh does not answer, the page is left as the server drew it.
func TestGistDetailsNone(t *testing.T) {
	stubGH(t, "")
	a := newGistApp(t)
	ctx := tab(t)
	open(t, ctx, a.URL("/"))
	waitFor(t, ctx, `document.querySelector("[data-gist-desc]") === null`)
	if eval[bool](t, ctx, `(`+shown+`)(".repo .owner") || (`+shown+`)(".repo .sep") || (`+shown+`)("[data-gist-secret]")`) {
		t.Error("an owner or a secret mark shows")
	}
}

// shown tells whether what a selector finds takes room on the page.
const shown = `(s) => { const e = document.querySelector(s); return e !== null && getComputedStyle(e).display !== "none"; }`
