package rest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/al-bo/rd-linkforge/internal/click"
	"github.com/al-bo/rd-linkforge/internal/link"
	"github.com/al-bo/rd-linkforge/internal/observability"
	"github.com/al-bo/rd-linkforge/internal/store"
)

func TestRequestLogsWithoutMetrics(t *testing.T) {
	var logs bytes.Buffer
	handler := NewServer("", link.NewService(store.New()),
		WithLogger(slog.New(slog.NewJSONHandler(&logs, nil))),
		WithAccounts(fakeAccounts{}),
		WithReadiness(func(context.Context) error {
			return errors.New("postgres://admin:private-password@192.0.2.42/linkforge")
		}),
	).Handler()

	for _, tc := range []struct {
		method, path, body string
		route, level       string
		status             int
	}{
		{"GET", "/healthz", "", "/healthz", "INFO", 200},
		{"POST", "/api/v1/auth/login", `{"email":"ann@example.com","password":"correct horse"}`, "/api/v1/auth/login", "INFO", 200},
		{"GET", "/api/v1/links/private-code/stats?key=private-query", "", "/api/v1/links/{code}/stats", "WARN", 401},
		{"GET", "/private-code", "", "/{code}", "WARN", 404},
		{"GET", "/private/unknown", "", "unmatched", "WARN", 404},
		{"POST", "/api/v1/auth/register", `{"email":"boom@example.com","password":"private-value"}`, "/api/v1/auth/register", "ERROR", 500},
		{"GET", "/readyz", "", "/readyz", "ERROR", 503},
	} {
		logs.Reset()
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer private-token")
		req.Header.Set("Cookie", "session=private-cookie")
		req.RemoteAddr = "192.0.2.42:4321"
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		for _, sensitive := range []string{"private", "192.0.2.42", "example.com", "correct horse", "tok-ann", "postgres://", "pq:"} {
			if strings.Contains(logs.String(), sensitive) {
				t.Fatalf("%s leaked sensitive data", tc.route)
			}
		}
		var count int
		for line := range strings.SplitSeq(strings.TrimSpace(logs.String()), "\n") {
			var record struct {
				Msg, Method, Route, Level string
				Status                    int
				Duration                  *float64 `json:"duration_ms"`
			}
			if err := json.Unmarshal([]byte(line), &record); err != nil {
				t.Fatal(err)
			}
			if record.Msg != "http request" {
				continue
			}
			count++
			if record.Route != tc.route || record.Method != tc.method || record.Level != tc.level ||
				record.Status != tc.status || record.Status != w.Code || record.Duration == nil || *record.Duration < 0 {
				t.Errorf("unexpected request log for %s: %s", tc.route, line)
			}
		}
		if count != 1 {
			t.Errorf("%s produced %d request logs, want 1", tc.route, count)
		}
	}
}

func TestLogLevelDoesNotFilterMetrics(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	metrics := observability.NewPrometheus()
	handler := NewServer("", nil, WithLogger(logger), WithMetrics(metrics)).Handler()
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/healthz", nil))
	w := httptest.NewRecorder()
	NewAdminServer("", metrics.Handler(), logger).Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if logs.Len() != 0 || !strings.Contains(w.Body.String(), `http_requests_total{route="/healthz",status="200"} 1`) {
		t.Error("expected a metric but no INFO log")
	}
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("private-method", "/healthz", nil))
	if !strings.Contains(logs.String(), `"method":"OTHER"`) || strings.Contains(logs.String(), "private-method") {
		t.Error("expected a warning with a sanitized method")
	}
}

func TestLiveUpgradeLoggedOnce(t *testing.T) {
	var logs bytes.Buffer
	hub := click.NewHub()
	defer hub.Close()
	handler := NewServer("", nil, WithPublisher(hub), WithVerifier(liveVerifier{time.Minute}),
		WithLogger(slog.New(slog.NewJSONHandler(&logs, nil)))).Handler()
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		handler.ServeHTTP(w, r)
	}))
	defer server.Close()
	conn := dialLive(t, server.URL)
	sendLiveAuth(t, conn, "valid")
	expectReady(t, conn)
	_ = conn.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("live handler still running")
	}
	var entry struct {
		Route  string
		Status int
	}
	if err := json.Unmarshal(logs.Bytes(), &entry); err != nil || entry.Route != "/ws/live" || entry.Status != 101 {
		t.Fatalf("expected a single log for the handshake, got %s", logs.String())
	}
}
