package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/al-bo/rd-linkforge/internal/auth"
	"github.com/al-bo/rd-linkforge/internal/link"
	"github.com/al-bo/rd-linkforge/internal/store"
	"github.com/al-bo/rd-linkforge/internal/transport/rest"
)

func runAPIImport(t *testing.T, ctx context.Context, origin, token, input string) (int, string, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "urls.txt")
	writeLoggingFile(t, path, input)
	var out, logs bytes.Buffer
	env := loggingEnv(t, map[string]string{"LF_ACCESS_TOKEN": token, "LF_LOG_LEVEL": "debug"})
	exit := run(ctx, []string{"import", "-in", path, "-api", origin}, env, &out, &logs)
	if token != "" && (strings.Contains(out.String(), token) || strings.Contains(logs.String(), token)) {
		t.Fatal("access token leaked in command output")
	}
	return exit, out.String(), logs.String()
}

func TestImportAPIAndResolve(t *testing.T) {
	tokens, err := auth.NewTokens(bytes.Repeat([]byte{42}, 32), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	token, err := tokens.Issue(t.Context(), auth.User{ID: "owner-1"})
	if err != nil {
		t.Fatal(err)
	}
	links := link.NewService(store.New())
	api := httptest.NewServer(rest.NewServer("", links, rest.WithVerifier(tokens)).Handler())
	defer api.Close()

	const target = "https://go.dev/doc/?lang=en&ref=private"
	input := "# comments and blank lines keep their line numbers\r\n\r\n " + target + " \r\ninvalid-url\nhttps://example.org"
	exit, out, logs := runAPIImport(t, t.Context(), api.URL+"/", token.Value, input)
	want := "line 3: 000001\nline 5: 000002\nimported: 2\nfailed: 1\nnot attempted: 0\n"
	if exit != 1 || out != want || !strings.Contains(logs, "line=4") || strings.Contains(out+logs, "ref=private") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", exit, out, logs)
	}

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, api.URL+"/api/v1/links/000001", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token.Value)
	resp, err := api.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var got map[string]string
	if err := json.NewDecoder(resp.Body).Decode(&got); err != nil || resp.StatusCode != 200 ||
		got["target"] != target || got["owner_id"] != "owner-1" {
		t.Fatalf("GET imported link: status=%d body=%v err=%v", resp.StatusCode, got, err)
	}

	resolver := startResolveServer(t, links)
	exit, out, logs = runCommand(t, "ping", "-addr", resolver.Addr())
	if exit != 0 || out != "PONG\n" || logs != "" {
		t.Fatalf("ping: exit=%d stdout=%q stderr=%q", exit, out, logs)
	}
	exit, out, logs = runCommand(t, "resolve", "-addr", resolver.Addr(), "000001")
	if exit != 0 || out != target+"\n" || logs != "" {
		t.Fatalf("resolve: exit=%d stdout=%q stderr=%q", exit, out, logs)
	}
}

func TestImportAPISettings(t *testing.T) {
	exit, out, logs := runCommand(t, "import", "-in", "urls", "-db", "db", "-api", "http://localhost:8080")
	if exit != 2 || out != "" || !strings.Contains(logs, "exactly one") {
		t.Fatalf("conflicting flags: exit=%d stdout=%q stderr=%q", exit, out, logs)
	}
	for _, tc := range []struct{ origin, token string }{
		{"http://localhost:8080", ""},
		{"http://localhost:8080", "Bearer secret"},
		{"ftp://localhost", "secret"},
		{"http://", "secret"},
		{"https://user:PRIVATE@localhost", "secret"},
		{"https://localhost?token=PRIVATE", "secret"},
		{"https://localhost/path", "secret"},
	} {
		exit, out, logs := runAPIImport(t, t.Context(), tc.origin, tc.token, "https://go.dev")
		if exit != 2 || out != "" || strings.Contains(logs, "PRIVATE") {
			t.Errorf("invalid settings: exit=%d stdout=%q stderr=%q", exit, out, logs)
		}
	}
}

func TestImportAPIResponses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{"created", 201, `{"code":"goDocs"}`, ""},
		{"expired token", 401, "SECRET", "LF_ACCESS_TOKEN"},
		{"server error", 500, "SECRET", "HTTP 500"},
		{"redirect", 307, "SECRET", "HTTP 307"},
		{"malformed response", 201, `{"code":"goDocs"} SECRET`, "invalid link response"},
		{"missing code", 201, `{}`, "invalid link response"},
		{"unsafe code", 201, `{"code":"SECRET\n"}`, "invalid link response"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != "POST" || r.URL.RequestURI() != "/api/v1/links" ||
					r.Header.Get("Authorization") != "Bearer private-token" || r.Header.Get("Content-Type") != "application/json" {
					t.Error("unexpected import request")
				}
				if tc.status == 307 {
					w.Header().Set("Location", "/redirected")
				}
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer api.Close()
			exit, out, logs := runAPIImport(t, t.Context(), api.URL, "private-token", "https://example.org\nhttps://go.dev")
			if tc.wantErr == "" {
				if exit != 0 || calls.Load() != 2 || out != "line 1: goDocs\nline 2: goDocs\nimported: 2\nfailed: 0\nnot attempted: 0\n" {
					t.Fatalf("success: exit=%d stdout=%q stderr=%q", exit, out, logs)
				}
			} else if exit != 1 || calls.Load() != 1 || !strings.Contains(logs, tc.wantErr) ||
				strings.Contains(out+logs, "SECRET") || out != "imported: 0\nfailed: 1\nnot attempted: 1\n" {
				t.Fatalf("failure: exit=%d calls=%d stdout=%q stderr=%q", exit, calls.Load(), out, logs)
			}
		})
	}
}

func TestImportAPICancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		cancel()
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
			t.Error("client did not cancel the pending request")
		}
	}))
	defer api.Close()
	exit, out, logs := runAPIImport(t, ctx, api.URL, "private-token", "https://go.dev\nhttps://example.com")
	if exit != 1 || !strings.Contains(out, "not attempted: 1") || !strings.Contains(logs, "context canceled") {
		t.Fatalf("exit=%d stdout=%q stderr=%q", exit, out, logs)
	}
}

func TestImportAPIStopsAfterPartialSuccess(t *testing.T) {
	var calls atomic.Int32
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"code":"abc123"}`)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer api.Close()
	input := "https://go.dev\nhttps://example.org\nhttps://example.com"
	exit, out, logs := runAPIImport(t, t.Context(), api.URL, "private-token", input)
	if exit != 1 || calls.Load() != 2 || !strings.Contains(logs, "line=2") ||
		out != "line 1: abc123\nimported: 1\nfailed: 1\nnot attempted: 1\n" {
		t.Fatalf("exit=%d calls=%d stdout=%q stderr=%q", exit, calls.Load(), out, logs)
	}
}
