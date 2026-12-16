package rest

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPprofOnlyOnAdmin(t *testing.T) {
	admin := NewAdminServer("", http.NotFoundHandler(), nil).Handler()
	public := NewServer("", nil).Handler()
	for _, path := range []string{
		"/debug/pprof/", "/debug/pprof/heap", "/debug/pprof/goroutine",
		"/debug/pprof/profile", "/debug/pprof/trace", "/debug/pprof/cmdline", "/debug/pprof/symbol",
	} {
		w := httptest.NewRecorder()
		public.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != http.StatusNotFound {
			t.Errorf("public GET %s = %d, want 404", path, w.Code)
		}
		w = httptest.NewRecorder()
		admin.ServeHTTP(w, httptest.NewRequest("POST", path, nil))
		if w.Code != http.StatusMethodNotAllowed {
			t.Errorf("admin POST %s = %d, want 405", path, w.Code)
		}
	}

	w := httptest.NewRecorder()
	admin.ServeHTTP(w, httptest.NewRequest("GET", "/debug/pprof/", nil))
	for _, name := range []string{"heap", "goroutine", "profile", "trace"} {
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), name) {
			t.Errorf("missing %s in pprof index (status %d)", name, w.Code)
		}
	}
	for _, name := range []string{"heap", "goroutine"} {
		w = httptest.NewRecorder()
		admin.ServeHTTP(w, httptest.NewRequest("GET", "/debug/pprof/"+name, nil))
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/octet-stream" ||
			!bytes.HasPrefix(w.Body.Bytes(), []byte{0x1f, 0x8b}) {
			t.Errorf("expected a gzip-compressed %s profile, got status %d", name, w.Code)
		}
	}
}

func TestAdminShutdownCancelsLongProfile(t *testing.T) {
	s := NewAdminServer("127.0.0.1:0", http.NotFoundHandler(), nil)
	entered := make(chan struct{})
	admin := s.admin
	s.admin = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		admin.ServeHTTP(w, r)
	})
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(t.Context()) })

	// A delta profile waits on the request context without taking the global CPU profiler.
	done := make(chan error, 1)
	go func() {
		client := http.Client{Timeout: 10 * time.Second}
		resp, err := client.Get("http://" + s.Addr() + "/debug/pprof/goroutine?seconds=60")
		if err == nil {
			err = resp.Body.Close()
		}
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("profile request ended before reaching the handler: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("profile request did not start")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatalf("shutdown blocked by active profile: %v", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
