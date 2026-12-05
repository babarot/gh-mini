package workspace

import (
	"bytes"
	"os/exec"
	"strconv"
	"sync"
)

// GistState is what the gist on GitHub holds against the clone, as of the
// last fetch or push.
type GistState struct {
	// Files are the names of the files at the top of the base, the
	// gist's files: a gist holds no directories.
	Files map[string]bool
	// Unpushed counts the commits HEAD has that the gist has not.
	Unpushed int
	// Revisions counts the gist's revisions, the commits of its branch.
	Revisions int
}

// Gist returns what the gist holds, or nil when the origin is no gist, or
// when its branch was never fetched or shares no history with HEAD: what
// cannot be known is not told as missing. It is read with changes off too,
// since it says what was pushed, not what changed.
func (w *Workspace) Gist() *GistState {
	if w.origin.Gist == "" {
		return nil
	}
	return w.gists.get(w.opts.Root)
}

// gistCache keeps the gist's state while the refs and the branch checked
// out stay as they are, as branchCache does.
type gistCache struct {
	mu    sync.Mutex
	key   string
	state *GistState
}

func (c *gistCache) get(dir string) *GistState {
	key := gitOutput(dir, "show-ref", "--head") + "\x00" + gitOutput(dir, "symbolic-ref", "-q", "HEAD")
	c.mu.Lock()
	defer c.mu.Unlock()
	if key != c.key {
		c.key, c.state = key, gitGistState(dir)
	}
	return c.state
}

func gitGistState(dir string) *GistState {
	_, ref := gitBase(dir)
	if ref == "" || gitOutput(dir, "merge-base", ref, "HEAD") == "" {
		return nil
	}
	out, err := exec.Command("git", "-C", dir, "ls-tree", "--name-only", "-z", ref).Output()
	if err != nil {
		return nil
	}
	s := &GistState{Files: map[string]bool{}}
	for name := range bytes.SplitSeq(out, []byte{0}) {
		if len(name) > 0 {
			s.Files[string(name)] = true
		}
	}
	// Against the branch's own on origin when it follows one, as
	// BranchInfo.Unpushed counts, else against the base
	since := ref
	if gitOutput(dir, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}") != "" {
		since = "@{upstream}"
	}
	s.Unpushed, _ = strconv.Atoi(gitOutput(dir, "rev-list", "--count", since+"..HEAD"))
	s.Revisions, _ = strconv.Atoi(gitOutput(dir, "rev-list", "--count", ref))
	return s
}
