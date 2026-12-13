package rest

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestSwaggerUI(t *testing.T) {
	e := newEnv(t)
	e.create("u1", `{"target":"https://go.dev","alias":"docs"}`)

	index := e.do("GET", "/docs/", "", "")
	if index.status != http.StatusOK || !strings.HasPrefix(index.header.Get("Content-Type"), "text/html") {
		t.Fatalf("GET /docs/ = %d, %q", index.status, index.header.Get("Content-Type"))
	}
	for _, file := range []string{"swagger-ui.css", "swagger-ui-bundle.js", "init.js"} {
		if !strings.Contains(index.body, "./"+file) {
			t.Errorf("missing local asset %s", file)
		}
	}
	initJS := e.do("GET", "/docs/init.js", "", "")
	if initJS.status != http.StatusOK || !strings.Contains(initJS.body, "/openapi.yaml") {
		t.Error("Swagger UI should load the public OpenAPI document")
	}
	want, err := os.ReadFile("openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	spec := e.do("GET", "/openapi.yaml", "", "")
	if spec.status != http.StatusOK || spec.body != string(want) || strings.Contains(spec.body, "localhost:8080") {
		t.Error("expected the embedded OpenAPI document for the current server")
	}
	if got := spec.header.Get("Content-Type"); got != "application/yaml" {
		t.Errorf("GET /openapi.yaml Content-Type = %q, want application/yaml", got)
	}

	e.do("GET", "/docs/missing", "", "").wantError(t, 404, "not_found")
	e.do("POST", "/docs/", "", "").wantError(t, 404, "not_found")
	if clicks := e.clicks.got(); len(clicks) != 0 {
		t.Errorf("loading documentation generated %d clicks", len(clicks))
	}
	r := e.do("GET", "/docs", "", "")
	if r.status != http.StatusFound || r.header.Get("Location") != "https://go.dev" {
		t.Errorf("short code docs = %d, Location %q", r.status, r.header.Get("Location"))
	}
}

func TestEmptyAliasGeneratesCode(t *testing.T) {
	e := newEnv(t)
	created := e.create("u1", `{"target":"https://go.dev","alias":""}`)
	if code, _ := created["code"].(string); code == "" {
		t.Fatal("expected a generated code for an empty alias")
	}
}

func TestSwaggerAssets(t *testing.T) {
	handler := NewServer("", nil).Handler()
	for path, mime := range map[string]string{
		"/docs/swagger-ui.css":       "text/css",
		"/docs/swagger-ui-bundle.js": "text/javascript",
	} {
		t.Run(path, func(t *testing.T) {
			get := func(accept, encoding string) *bytes.Buffer {
				t.Helper()
				req := httptest.NewRequest("GET", path, nil)
				req.Header.Set("Accept-Encoding", accept)
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), mime) ||
					w.Header().Get("Content-Encoding") != encoding || w.Header().Get("Vary") != "Accept-Encoding" {
					t.Fatalf("Accept-Encoding %q returned %d, %v", accept, w.Code, w.Header())
				}
				return w.Body
			}
			reader, err := gzip.NewReader(get("br, gzip", "gzip"))
			if err != nil {
				t.Fatal(err)
			}
			defer reader.Close()
			asset, err := io.ReadAll(reader)
			if err != nil {
				t.Fatal(err)
			}
			if len(asset) == 0 || !bytes.Equal(asset, get("gzip;q=0", "").Bytes()) {
				t.Error("expected matching, non-empty gzip and identity representations")
			}
		})
	}
}
