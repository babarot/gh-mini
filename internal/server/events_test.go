package server

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/babarot/gh-mini/internal/workspace"
)

// However many changes come before the stream writes, none is lost: each
// directory's are merged into one, and a theme saved is told once.
func TestStreamMergesChanges(t *testing.T) {
	var ss streams
	st := ss.subscribe()
	for _, c := range []change{
		{Dir: "/a", Gen: "1", Paths: []string{"a.md"}, Seq: 1},
		{Dir: "/b", Gen: "2", Paths: []string{"x.md"}, Seq: 1},
		{Dir: "/a", Gen: "1", Paths: []string{"b.md", "a.md"}, Seq: 2},
		{Dir: "/a", Gen: "1", Structure: true, Seq: 3},
		{Dir: "/b", Gen: "2", Paths: []string{"y.md"}, Seq: 2},
	} {
		ss.publish(c)
	}
	ss.publishTheme()
	ss.publishTheme()
	<-st.ready
	got, theme := st.take()
	if len(got) != 2 || !theme {
		t.Fatalf("pending = %+v, theme %v", got, theme)
	}
	if a := got[0]; a.Dir != "/a" || a.Gen != "1" || !slices.Equal(a.Paths, []string{"a.md", "b.md"}) || !a.Structure || a.Seq != 3 {
		t.Errorf("first directory's change = %+v", a)
	}
	if b := got[1]; b.Dir != "/b" || b.Gen != "2" || !slices.Equal(b.Paths, []string{"x.md", "y.md"}) || b.Structure || b.Seq != 2 {
		t.Errorf("second directory's change = %+v", b)
	}
	if got, theme := st.take(); len(got) != 0 || theme {
		t.Errorf("still pending after take: %+v, theme %v", got, theme)
	}

	// A directory served again numbers its changes from one: they are not
	// merged with those of the server before
	ss.publish(change{Dir: "/a", Gen: "1", Paths: []string{"old.md"}, Seq: 42})
	ss.publish(change{Dir: "/a", Gen: "3", Paths: []string{"new.md"}, Seq: 1})
	got, _ = st.take()
	if len(got) != 2 || got[0].Gen != "1" || got[0].Seq != 42 || got[1].Gen != "3" || got[1].Seq != 1 || !slices.Equal(got[1].Paths, []string{"new.md"}) {
		t.Errorf("changes of two generations = %+v", got)
	}
	ss.unsubscribe(st)
	ss.publish(change{Dir: "/a"})
	if got, _ := st.take(); len(got) != 0 {
		t.Errorf("told after unsubscribing: %+v", got)
	}
}

// A page catching up gets the changes after the latest it shows, merged,
// or a resync when they are no longer all kept.
func TestHubSince(t *testing.T) {
	h := newHub()
	if c := h.since(0); c.Resync || c.Seq != 0 || len(c.Paths) != 0 {
		t.Errorf("nothing changed: %+v", c)
	}
	h.publish(change{Paths: []string{"a.md"}})
	h.publish(change{Paths: []string{"b.md"}, Structure: true})
	h.publish(change{Paths: []string{"a.md"}})
	if c := h.since(1); c.Resync || c.Seq != 3 || !slices.Equal(c.Paths, []string{"b.md", "a.md"}) || !c.Structure {
		t.Errorf("since 1: %+v", c)
	}
	if c := h.since(3); c.Resync || c.Seq != 3 || len(c.Paths) != 0 || c.Structure {
		t.Errorf("since the latest: %+v", c)
	}
	if c := h.since(4); !c.Resync {
		t.Errorf("a change to come: %+v", c)
	}
	for range maxHistory {
		h.publish(change{Paths: []string{"c.md"}})
	}
	if c := h.since(2); !c.Resync {
		t.Errorf("changes no longer kept: %+v", c)
	}
	if c := h.since(3); c.Resync || !slices.Equal(c.Paths, []string{"c.md"}) {
		t.Errorf("since the oldest kept: %+v", c)
	}
}

// A page of another server, started before this one or serving the
// directory before this one, is told to read everything again: its numbers
// are not this server's.
func TestServeChangesBoot(t *testing.T) {
	root, _ := newTestRepo(t)
	srv, err := New(ServerOptions{}, DirOptions{Root: root, Name: "repo"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	srv.hub.publish(change{Paths: []string{"a.md"}})
	for _, tt := range []struct {
		boot, gen string
		resync    bool
	}{
		{srv.site.boot, srv.gen, false},
		{"other", srv.gen, true},
		{"", srv.gen, true},
		{srv.site.boot, "other", true},
		{srv.site.boot, "", true},
	} {
		r := get(t, srv.Handler(), "/_mini/api/changes?since=0&boot="+tt.boot+"&gen="+tt.gen)
		var c change
		if err := json.Unmarshal([]byte(r.body), &c); err != nil {
			t.Fatalf("boot %q, gen %q: %v: %s", tt.boot, tt.gen, err, r.body)
		}
		if c.Resync != tt.resync || c.Seq != 1 || c.Dir != srv.key || c.Gen != srv.gen || (!tt.resync && !slices.Equal(c.Paths, []string{"a.md"})) {
			t.Errorf("boot %q, gen %q: %+v", tt.boot, tt.gen, c)
		}
	}
}

// The directories of a site share one event stream, which tells each
// change with its directory's key and generation, and a theme saved on
// its own.
func TestSiteEvents(t *testing.T) {
	site := NewSite(ServerOptions{})
	var srvs []*Server
	for _, name := range []string{"one", "two"} {
		root, _ := newTestRepo(t)
		srv, err := site.Open(DirOptions{Root: root, Name: name})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { srv.Close() })
		srvs = append(srvs, srv)
	}
	if srvs[0].key == srvs[1].key || srvs[0].gen == srvs[1].gen {
		t.Fatalf("two directories with key %q and generation %q", srvs[0].key, srvs[0].gen)
	}
	ts := httptest.NewServer(srvs[0].Handler())
	t.Cleanup(ts.Close)
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/_mini/events", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := bufio.NewScanner(resp.Body)
	next := func(prefix string) string {
		t.Helper()
		for lines.Scan() {
			if l := lines.Text(); strings.HasPrefix(l, prefix) {
				return strings.TrimPrefix(l, prefix)
			}
		}
		t.Fatalf("no line %q: %v", prefix, lines.Err())
		return ""
	}
	if boot := next("data: "); boot != site.boot {
		t.Fatalf("boot %q, want %q", boot, site.boot)
	}
	srvs[1].notify(workspace.Event{Paths: []string{"b.md"}})
	var c change
	if err := json.Unmarshal([]byte(next("data: ")), &c); err != nil {
		t.Fatal(err)
	}
	if c.Dir != srvs[1].key || c.Gen != srvs[1].gen || !slices.Equal(c.Paths, []string{"b.md"}) || c.Seq != 1 {
		t.Errorf("change = %+v", c)
	}
	srvs[0].notify(workspace.Event{Theme: true})
	if e := next("event: "); e != "theme" {
		t.Errorf("event %q, want theme", e)
	}
	if srvs[0].hub.current() != 0 {
		t.Error("a theme saved was numbered as a change of the directory")
	}
}
