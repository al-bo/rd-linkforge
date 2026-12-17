package rest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRequestLimitsAndPrivacy(t *testing.T) {
	handler := NewServer("", nil, WithAccounts(fakeAccounts{}), WithVerifier(fakeVerifier{})).Handler()
	const login = `{"email":"ann@example.com","password":"correct horse"}`
	full := login + strings.Repeat(" ", maxBodyBytes-len(login))
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"at limit", full, 200},
		{"over limit after valid object", full + " ", 400},
		{"unknown field", `{"private-field":"private-value"}`, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(tc.body))
			r.ContentLength = -1
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != tc.status || strings.Contains(w.Body.String(), "private-") {
				t.Fatalf("unexpected login response, status %d", w.Code)
			}
			for name, want := range map[string]string{
				"Cache-Control": "no-store", "X-Content-Type-Options": "nosniff",
				"Referrer-Policy": "no-referrer", "X-Frame-Options": "DENY",
			} {
				if got := w.Header().Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}
	req := httptest.NewRequest("GET", "/api/v1/links", nil)
	req.Header.Add("Authorization", "Bearer tok-ann")
	req.Header.Add("Authorization", "Bearer tok-joe")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusUnauthorized {
		t.Errorf("ambiguous authorization returned %d, want 401", w.Code)
	}
}

func TestHTTPServerLimits(t *testing.T) {
	for _, s := range []*Server{
		NewServer("127.0.0.1:0", nil),
		NewAdminServer("127.0.0.1:0", http.NotFoundHandler(), nil),
	} {
		if err := s.Start(t.Context()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
		srv := s.httpServer
		if srv.ReadHeaderTimeout != 5*time.Second || srv.ReadTimeout != 10*time.Second ||
			srv.WriteTimeout != 15*time.Second || srv.IdleTimeout != 60*time.Second || srv.MaxHeaderBytes != 16<<10 {
			t.Error("unexpected HTTP server limits")
		}
		req, err := http.NewRequestWithContext(t.Context(), "GET", "http://"+s.Addr()+"/healthz", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Large", strings.Repeat("x", 32<<10))
		client := http.Client{Timeout: 3 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
			t.Errorf("oversized header returned %d, want 431", resp.StatusCode)
		}
	}
}
