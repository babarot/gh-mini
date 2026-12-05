package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/babarot/gh-mini/internal/instance"
	"github.com/babarot/gh-mini/internal/server"
)

func newTestRegistry(t *testing.T) (*registry, chan struct{}) {
	t.Helper()
	emptied := make(chan struct{})
	g := newRegistry(server.NewSite(server.ServerOptions{}), func() { close(emptied) })
	t.Cleanup(func() {
		for _, d := range g.Dirs() {
			g.Close(d.Dir)
		}
	})
	return g, emptied
}

// A directory that cannot be opened again is no longer served, and the
// server stops once it serves none, rather than taking more.
func TestRegistryReopenFails(t *testing.T) {
	g, emptied := newTestRegistry(t)
	root := realPath(t.TempDir())
	_, release, done, err := g.Open(instance.OpenRequest{Root: root, Path: "/"})
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	// The workspace refuses the directory once it cannot be read
	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(root, 0o755) }()
	if _, _, _, err := g.Open(instance.OpenRequest{Root: root, Path: "/", Explicit: true}); err == nil {
		t.Skip("the directory could still be opened")
	}
	select {
	case <-done:
	default:
		t.Error("its holders were not told")
	}
	<-emptied
	if _, _, _, err := g.Open(instance.OpenRequest{Root: realPath(t.TempDir()), Path: "/"}); err == nil || !strings.Contains(err.Error(), "stopping") {
		t.Errorf("opened while stopping: %v", err)
	}
}

// A file goes to the innermost directory served that holds it, and a
// directory given as one is served on its own.
func TestRegistryClosest(t *testing.T) {
	g, _ := newTestRegistry(t)
	root := mkdirs(t)
	inner := filepath.Join(root, "a")
	for _, r := range []string{root, inner} {
		if _, _, _, err := g.Open(instance.OpenRequest{Root: r, Path: "/", Background: true}); err != nil {
			t.Fatal(err)
		}
	}
	reply, _, _, err := g.Open(instance.OpenRequest{Root: filepath.Join(root, "a", "b"), Path: "/c.md", Background: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := server.DirPrefix(inner) + "/b/c.md"; reply.Path != want || reply.Dir != inner {
		t.Errorf("got %+v, want %s in %s", reply, want, inner)
	}
	if n := len(g.Dirs()); n != 2 {
		t.Errorf("%d directories served, want 2", n)
	}
}
