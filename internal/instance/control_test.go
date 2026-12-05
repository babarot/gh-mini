package instance

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeControl opens what it is asked to, and tells what it did.
type fakeControl struct {
	mu       sync.Mutex
	opened   []OpenRequest
	released int
	closed   []string
	done     chan struct{}
	err      error
}

func (c *fakeControl) Open(req OpenRequest) (OpenReply, func(), <-chan struct{}, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return OpenReply{}, nil, nil, c.err
	}
	c.opened = append(c.opened, req)
	if c.done == nil {
		c.done = make(chan struct{})
	}
	release := func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.released++
	}
	return OpenReply{Path: "/~/x" + req.Path, Dir: req.Root}, release, c.done, nil
}

func (c *fakeControl) Close(dir string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = append(c.closed, dir)
	if dir != "/x" {
		return false
	}
	if c.done != nil {
		close(c.done)
	}
	return true
}

func (c *fakeControl) Dirs() []Served {
	return []Served{{Dir: "/x", Repo: "owner/name", Path: "/~/x/", Background: true}}
}

func (c *fakeControl) releases() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.released
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatalf("waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// A directory opened in the foreground is held by the request, which the
// server lets go of when the gh-mini that sent it does.
func TestOpenHeld(t *testing.T) {
	ctl := &fakeControl{}
	in, _ := serve(t, t.TempDir(), ctl)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req := OpenRequest{Root: "/x", Path: "/a.md", Options: DirOptions{Skip: []string{".git"}, Translations: "suffix"}, Explicit: true}
	o, err := in.Open(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if o.Path != "/~/x/a.md" || o.Dir != "/x" {
		t.Errorf("reply %+v", o.OpenReply)
	}
	if got := ctl.opened[0]; got.Root != "/x" || !got.Explicit || got.Options.Translations != "suffix" {
		t.Errorf("the server was asked %+v", got)
	}
	// Held past the context of the answer
	cancel()
	time.Sleep(100 * time.Millisecond)
	if ctl.releases() != 0 {
		t.Fatal("let go of when the answer's context ended")
	}
	o.Release()
	waitUntil(t, "the server to let go", func() bool { return ctl.releases() == 1 })

	// Taken away by --shutdown, the gh-mini holding it is told
	o, err = in.Open(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	waited := make(chan struct{})
	go func() {
		o.Wait()
		close(waited)
	}()
	if err := in.CloseDir(context.Background(), "/x"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("the gh-mini holding it was not told")
	}
	if err := in.CloseDir(context.Background(), "/y"); !errors.Is(err, ErrNotServed) {
		t.Errorf("closing a directory not served: %v", err)
	}
}

// One opened with --background is answered and let go of at once.
func TestOpenBackground(t *testing.T) {
	ctl := &fakeControl{}
	in, _ := serve(t, t.TempDir(), ctl)
	o, err := in.Open(context.Background(), OpenRequest{Root: "/x", Path: "/", Background: true})
	if err != nil {
		t.Fatal(err)
	}
	if o.Path != "/~/x/" {
		t.Errorf("reply %+v", o.OpenReply)
	}
	o.Wait()
	dirs, err := in.Dirs(context.Background())
	if err != nil || len(dirs) != 1 || dirs[0].Dir != "/x" || !dirs[0].Background {
		t.Errorf("Dirs = %+v, %v", dirs, err)
	}
}

// What the server refuses comes back as it tells it, and a request with a
// field it does not know is refused, not taken without it.
func TestOpenRefused(t *testing.T) {
	ctl := &fakeControl{err: errors.New("gh-mini cannot serve it")}
	in, _ := serve(t, t.TempDir(), ctl)
	if _, err := in.Open(context.Background(), OpenRequest{Root: "/", Path: "/"}); err == nil || err.Error() != "gh-mini cannot serve it" {
		t.Errorf("err = %v", err)
	}
	h := in.Handler(&fakeControl{}, func() {})
	r := httptest.NewRequest(http.MethodPost, Path+"open", strings.NewReader(`{"root":"/x","path":"/","later":true}`))
	r.Header.Set("Authorization", "Bearer "+in.Token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "later") {
		t.Errorf("unknown field: %d %s", w.Code, w.Body.String())
	}
}

// Lock keeps a second gh-mini waiting until the first lets go.
func TestLock(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "servers")
	unlock, err := Lock(dir, 6419)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan struct{})
	go func() {
		// Another file of the same lock, as another process would open
		u, err := Lock(dir, 6419)
		if err == nil {
			defer u()
		}
		close(got)
	}()
	select {
	case <-got:
		t.Fatal("locked twice")
	case <-time.After(200 * time.Millisecond):
	}
	// Another port is not kept waiting
	other, err := Lock(dir, 6420)
	if err != nil {
		t.Fatal(err)
	}
	other()
	unlock()
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting after unlock")
	}
}
