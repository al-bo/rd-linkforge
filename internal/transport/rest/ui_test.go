package rest

import (
	"net/http"
	"strings"
	"testing"
)

func TestWebDashboard(t *testing.T) {
	e := newEnv(t)
	e.create("u1", `{"target":"https://go.dev","alias":"app"}`)

	root := e.do("GET", "/", "", "")
	if root.status != http.StatusFound || root.header.Get("Location") != "/app/" {
		t.Fatalf("GET / = %d, Location %q", root.status, root.header.Get("Location"))
	}

	index := e.do("GET", "/app/", "", "")
	if index.status != http.StatusOK || !strings.HasPrefix(index.header.Get("Content-Type"), "text/html") {
		t.Fatalf("GET /app/ = %d, %q", index.status, index.header.Get("Content-Type"))
	}
	for _, part := range []string{`<html lang="en">`, "./vendor/alpine-csp.min.js", "./analytics.js", "./app.js", "./app.css"} {
		if !strings.Contains(index.body, part) {
			t.Errorf("missing %q in the dashboard", part)
		}
	}
	csp := index.header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") || strings.Contains(csp, "unsafe-eval") {
		t.Errorf("unexpected Content-Security-Policy %q", csp)
	}

	for file, mime := range map[string]string{
		"app.css":                    "text/css",
		"app.js":                     "text/javascript",
		"analytics.js":               "text/javascript",
		"vendor/alpine-csp.min.js":   "text/javascript",
		"vendor/manrope-latin.woff2": "font/woff2",
		"mark.svg":                   "image/svg+xml",
		"icons.svg":                  "image/svg+xml",
		"chain.webp":                 "image/webp",
	} {
		r := e.do("GET", "/app/"+file, "", "")
		if r.status != http.StatusOK || !strings.HasPrefix(r.header.Get("Content-Type"), mime) || len(r.body) == 0 {
			t.Errorf("GET /app/%s = %d, %q, %d bytes", file, r.status, r.header.Get("Content-Type"), len(r.body))
		}
	}
	e.do("GET", "/app/missing", "", "").wantError(t, 404, "not_found")
	e.do("POST", "/app/", "", "").wantError(t, 404, "not_found")
	if clicks := e.clicks.got(); len(clicks) != 0 {
		t.Errorf("loading the dashboard generated %d clicks", len(clicks))
	}
	short := e.do("GET", "/app", "", "")
	if short.status != http.StatusFound || short.header.Get("Location") != "https://go.dev" {
		t.Errorf("short code app = %d, Location %q", short.status, short.header.Get("Location"))
	}
}
