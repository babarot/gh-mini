package server

import (
	"net/http"
	"strings"
)

// contentSecurityPolicy is the CSP of gh-mini's pages, a second guard
// behind the sanitizing of HTML in Markdown: scripts run only from this
// origin, which answers a script asked for with gh-mini's own files only
// (see scriptDest), so nothing a file manages to put in a page runs. That
// holds in browsers that tell what a request is for, as all current ones
// do; an older one may still be given a file asked for with ?raw.
//
//   - style-src allows inline styles: Mermaid and MathJax add <style>
//     while drawing, and styles run no code
//   - img-src allows any image, as Markdown shows badges and the like
//   - worker-src allows blob:, as MathJax makes its speech worker so; only
//     gh-mini's scripts can make one
//   - frame-src allows the directory's previews only
func (s *Server) contentSecurityPolicy(r *http.Request) string {
	frame := "'none'"
	if s.previews(r) {
		frame = s.previewOrigin()
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self' 'unsafe-inline'",
		"img-src * data: blob:",
		"font-src 'self' data:",
		"connect-src 'self'",
		"worker-src 'self' blob:",
		"frame-src " + frame,
		"object-src 'none'",
		"base-uri 'none'",
		"form-action 'none'",
	}, "; ")
}
