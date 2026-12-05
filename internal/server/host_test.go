package server

import (
	"net/http"
	"testing"
)

func TestUnknownHost(t *testing.T) {
	srv, _ := newPreviewServer(t)
	srv.site.opts.Hosts = []string{"box.local"}
	token := withToken(srv)
	for host, known := range map[string]bool{
		"localhost":           true,
		"localhost:6419":      true,
		"LOCALHOST.:6419":     true,
		"docs.localhost:6419": true,
		"127.0.0.1:6419":      true,
		"[::1]:6419":          true,
		"192.168.1.20:6419":   true,
		"box.local:6419":      true,
		"Box.Local":           true,
		"attacker.example":    false,
		"localhost.example":   false,
		"box.local.example":   false,
		"":                    false,
	} {
		want := http.StatusForbidden
		if known {
			want = http.StatusOK
		}
		setHost := func(r *http.Request) { r.Host = host }
		// The preview port knows a directory by its name only
		preview := want
		if known {
			preview = http.StatusNotFound
		}
		for _, tt := range []struct {
			name       string
			code, want int
		}{
			{"tree", get(t, srv.Handler(), "/_mini/api/tree", setHost).code, want},
			{"raw", get(t, srv.Handler(), "/README.md?raw", setHost).code, want},
			{"preview", previewGet(t, srv, http.MethodGet, "/site/index.html", token, setHost).code, preview},
		} {
			if tt.code != tt.want {
				t.Errorf("%s with Host %q: status = %d, want %d", tt.name, host, tt.code, tt.want)
			}
		}
	}
}
