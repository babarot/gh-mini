package server

import (
	"net/url"
	"path/filepath"
	"strings"
)

// dirPrefix is the path a directory is known by among the directories a
// server may serve, made from where it is so that it stays the same from
// one run to the next: /~/ and the way from the home directory for one
// under it, its absolute path for one elsewhere. It is escaped as a URL
// path is and has no slash at the end; root and home have their symlinks
// resolved.
func dirPrefix(root, home string) string {
	p := filepath.ToSlash(shortenHome(root, home))
	if !strings.HasPrefix(p, "/") {
		// ~/... and a Windows volume, such as D:/work
		p = "/" + p
	}
	p = strings.TrimSuffix(p, "/")
	return (&url.URL{Path: p}).EscapedPath()
}

// DirPrefix is the path a server serves the directory at root under.
func DirPrefix(root string) string {
	return dirPrefix(root, homeDir())
}
