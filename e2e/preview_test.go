package e2e

import (
	"context"
	"testing"

	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

// The preview of an HTML file takes the height of the window, and the box
// of its last commit above it stays a line.
func TestHTMLPreviewLayout(t *testing.T) {
	a := newRepoApp(t, map[string]string{"page.html": "<!doctype html><h1>Page</h1>\n"}, func(a *app) {})
	ctx := tab(t)
	open(t, ctx, a.URL("/page.html?preview=1"))
	waitFor(t, ctx, `document.body.dataset.kind === "html" && document.querySelector(".commit") !== null`)
	height := func(sel string) float64 {
		t.Helper()
		return eval[float64](t, ctx, `document.querySelector("`+sel+`").getBoundingClientRect().height`)
	}
	if h := height(".commit"); h > 60 {
		t.Errorf("commit box is %.0fpx high", h)
	}
	if h := height(".html-preview"); h < 400 {
		t.Errorf("preview is %.0fpx high", h)
	}
}

// A preview runs the file's scripts at an origin of its own, which serves
// what they load and the pages they go to, and shows again when the page
// reloads. The files tell the page what they did by postMessage, as the
// page cannot look into another origin.
func TestHTMLPreview(t *testing.T) {
	a := newApp(t, map[string]string{
		"page.html": `<!doctype html><script>
fetch("data.txt").then((r) => r.text()).then((t) => {
  parent.postMessage("page:" + t + ":" + location.hostname.endsWith(".localhost"), "*");
  // Once, follow a link of the preview to another page of it
  if (!sessionStorage.went) { sessionStorage.went = 1; location.href = "next.html"; }
});
</script>`,
		"next.html": `<!doctype html><script>parent.postMessage("next", "*")</script>`,
		"data.txt":  "data",
	})
	ctx := tab(t)
	// Every document of the tab keeps what it is told, the page's included
	run(t, ctx, chromedp.ActionFunc(func(ctx context.Context) error {
		_, err := page.AddScriptToEvaluateOnNewDocument(`window.told = []; addEventListener("message", (e) => told.push(e.data));`).Do(ctx)
		return err
	}))
	open(t, ctx, a.URL("/page.html?preview=1"))
	waitFor(t, ctx, `told.includes("page:data:true") && told.includes("next")`)

	// The page reloads with the preview, as live reload does
	subscribed(t, ctx)
	a.write("page.html", `<!doctype html><script>parent.postMessage("again", "*")</script>`)
	waitFor(t, ctx, `window.told && told.includes("again")`)

	// The page's own origin cannot read the preview's files
	eval[any](t, ctx, `fetch(document.querySelector(".html-preview").src).then(() => window.read = "yes", () => window.read = "no")`)
	waitFor(t, ctx, `window.read !== undefined`)
	if eval[string](t, ctx, `window.read`) != "no" {
		t.Error("the page read a file of the preview")
	}
}
