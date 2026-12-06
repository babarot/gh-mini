package e2e

import (
	"regexp"
	"testing"

	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/kb"
)

// The switcher lists the directories the server serves, under the button
// by the repository's name and in the middle of the page with ⌘K (Ctrl+K
// but on a Mac), and goes to the one picked.
func TestSwitcher(t *testing.T) {
	a := newApp(t, map[string]string{"doc.md": "# A\n"})
	b := a.another(map[string]string{"doc.md": "# B\n"})
	ctx := tab(t)
	open(t, ctx, a.URL("/doc.md"))

	rows := `document.querySelectorAll("#mini\\.dirs .dirs-row")`
	run(t, ctx, chromedp.Click(`#mini\.dirs-open`, chromedp.ByQuery))
	waitFor(t, ctx, rows+`.length === 2`)
	if got := eval[string](t, ctx, `document.querySelector("#mini\\.dirs [aria-current=page] small").textContent`); got != a.root {
		t.Errorf("the current directory is %q, want %s", got, a.root)
	}
	// Typing narrows the list, and Enter goes to the one left
	run(t, ctx, chromedp.SendKeys(`#mini\.dirs input`, "other", chromedp.ByQuery))
	waitFor(t, ctx, rows+`.length === 1`)
	run(t, ctx, chromedp.KeyEvent("\r"))
	waitFor(t, ctx, `location.pathname === `+q(b.srv.Base()+"/"))

	// ⌘K opens the palette even while typing in the tree's filter, and
	// again closes it
	mod := input.ModifierCtrl
	if regexp.MustCompile(`Mac`).MatchString(eval[string](t, ctx, `navigator.platform`)) {
		mod = input.ModifierMeta
	}
	run(t, ctx, chromedp.Focus(`#mini\.tree-filter`, chromedp.ByQuery))
	run(t, ctx, chromedp.KeyEvent("k", chromedp.KeyModifiers(mod)))
	waitFor(t, ctx, `document.getElementById("mini.dirs-palette").open && document.querySelectorAll("#mini\\.dirs-palette .dirs-row").length === 2`)
	if v := eval[string](t, ctx, `document.getElementById("mini.tree-filter").value`); v != "" {
		t.Errorf("⌘K was typed into the filter: %q", v)
	}
	run(t, ctx, chromedp.KeyEvent("k", chromedp.KeyModifiers(mod)))
	waitFor(t, ctx, `!document.getElementById("mini.dirs-palette").open`)
	run(t, ctx, chromedp.KeyEvent("k", chromedp.KeyModifiers(mod)))
	waitFor(t, ctx, `document.querySelectorAll("#mini\\.dirs-palette .dirs-row").length === 2`)
	run(t, ctx, chromedp.KeyEvent(kb.ArrowDown))
	run(t, ctx, chromedp.KeyEvent(kb.ArrowDown))
	run(t, ctx, chromedp.KeyEvent("\r"))
	waitFor(t, ctx, `location.pathname === `+q(a.srv.Base()+"/"))
}
