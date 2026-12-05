package e2e

import (
	"testing"
)

// A gist's clone marks what the gist does not have, and a push, which
// changes no file, reloads its pages so that the marks go.
func TestGistPush(t *testing.T) {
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
