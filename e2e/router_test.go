package e2e

import (
	"slices"
	"testing"

	"github.com/chromedp/chromedp"

	"github.com/babarot/gh-mini/internal/server"
)

// One server serves two directories, each under a path of its own, on one
// event stream: a change reloads the pages of its own directory only,
// though the other has a file of the same name, and each keeps what it
// stores apart.
func TestTwoDirs(t *testing.T) {
	a := newApp(t, map[string]string{"doc.md": "# A\n"})
	b := a.another(map[string]string{"doc.md": "# B\n"})
	ta, tb := tab(t), tab(t)
	open(t, ta, a.URL("/doc.md"))
	open(t, tb, b.URL("/doc.md"))
	subscribed(t, ta)
	subscribed(t, tb)
	if eval[string](t, ta, heading) != "A" || eval[string](t, tb, heading) != "B" {
		t.Fatal("the directories show each other's files")
	}

	eval[any](t, ta, `window.marker = 1`)
	b.write("doc.md", "# B2\n")
	waitFor(t, tb, heading+` === "B2"`)
	eval[any](t, tb, `window.marker = 1`)
	a.write("doc.md", "# A2\n")
	waitFor(t, ta, heading+` === "A2"`)
	if !eval[bool](t, tb, `window.marker === 1`) {
		t.Error("a change of one directory reloaded the other's page")
	}

	// The top lists both
	run(t, ta, chromedp.Navigate("http://"+a.addr+"/"))
	waitFor(t, ta, `document.body.dataset.kind === "list"`)
	for _, d := range []*app{a, b} {
		if !eval[bool](t, ta, `document.querySelector(`+q(`a[href="`+d.srv.Base()+`/"]`)+`) !== null`) {
			t.Errorf("%s is not listed", d.srv.Base())
		}
	}

	// What a page stores is kept apart for each directory
	open(t, ta, a.URL("/doc.md"))
	eval[any](t, ta, `localStorage.clear()`)
	open(t, ta, a.URL("/doc.md"))
	open(t, tb, b.URL("/doc.md"))
	keys := `Object.keys(localStorage).filter((k) => k.startsWith("gh-mini:")).map((k) => k.split(":")[1])`
	eval[any](t, ta, `localStorage.setItem("gh-mini:" + document.body.dataset.key + ":x", "1")`)
	eval[any](t, tb, `localStorage.setItem("gh-mini:" + document.body.dataset.key + ":x", "2")`)
	got := eval[[]string](t, ta, keys)
	if len(got) < 2 || !slices.Contains(got, a.srv.Base()) || !slices.Contains(got, b.srv.Base()) {
		t.Errorf("stored under %q", got)
	}
}

// A directory opened again, with other options, reloads the pages open on
// it: their changes were numbered by the server before.
func TestReopenReloads(t *testing.T) {
	a := newApp(t, map[string]string{"doc.md": "# A\n"})
	b := a.another(map[string]string{"doc.md": "# B\n"})
	ta, tb := tab(t), tab(t)
	open(t, ta, a.URL("/doc.md"))
	open(t, tb, b.URL("/doc.md"))
	subscribed(t, ta)
	subscribed(t, tb)
	eval[any](t, ta, `window.marker = 1`)
	eval[any](t, tb, `window.marker = 1`)
	gen := eval[string](t, ta, `document.body.dataset.gen`)

	a.srv.Close()
	srv, err := a.site.Open(server.DirOptions{Root: a.root, Name: "mini", Reload: true, NoChanges: true})
	if err != nil {
		t.Fatal(err)
	}
	a.srv = srv
	srv.TellOpened()
	waitFor(t, ta, `window.marker === undefined && document.body.dataset.gen !== `+q(gen))
	if !eval[bool](t, tb, `window.marker === 1`) {
		t.Error("opening one directory again reloaded the other's page")
	}
}
