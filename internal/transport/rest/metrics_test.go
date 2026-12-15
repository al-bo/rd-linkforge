package rest

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/al-bo/rd-linkforge/internal/auth"
	"github.com/al-bo/rd-linkforge/internal/click"
	"github.com/al-bo/rd-linkforge/internal/observability"
)

func TestMetricsRoutesAndLiveUpgrade(t *testing.T) {
	m := observability.NewPrometheus()
	admin := NewAdminServer("", m.Handler(), nil).Handler()
	scrape := func() string {
		t.Helper()
		w := httptest.NewRecorder()
		admin.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	for _, path := range []string{"/", "/readyz", "/app/", "/api/v1/links", "/ws/live"} {
		w := httptest.NewRecorder()
		admin.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != 404 {
			t.Errorf("admin GET %s = %d", path, w.Code)
		}
	}

	hub := click.NewHub(click.WithHubMetrics(m))
	defer hub.Close()
	tokens, err := auth.NewTokens(bytes.Repeat([]byte{42}, 32), time.Minute, auth.WithTokenClock(func() time.Time { return epoch }))
	if err != nil {
		t.Fatal(err)
	}
	token, err := tokens.Issue(t.Context(), auth.User{ID: "private-owner"})
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, WithPublisher(hub), WithVerifier(tokens), WithMetrics(m))
	e.do("GET", "/metrics", "", "").wantError(t, 404, "not_found")
	e.do("GET", "/private-code?key=private-query", "", "").wantError(t, 404, "not_found")
	e.do("GET", "/api/v1/links/private-code/stats", "", "").wantError(t, 401, "unauthorized")
	e.do("GET", "/private/path", "", "").wantError(t, 404, "not_found")
	conn := dialLive(t, e.api.URL)
	sendLiveAuth(t, conn, token.Value)
	expectReady(t, conn)
	body := scrape()
	for _, sample := range []string{
		`http_requests_total{route="/api/v1/links/{code}/stats",status="401"} 1`,
		`http_requests_total{route="unmatched",status="404"} 1`,
		`http_requests_total{route="/ws/live",status="101"} 1`,
		"ws_connections 1",
	} {
		if !strings.Contains(body, "\n"+sample+"\n") {
			t.Errorf("missing sample %s", sample)
		}
	}
	if strings.Contains(body, "private") || strings.Contains(body, token.Value) {
		t.Error("metrics contain sensitive or unbounded labels")
	}
	hub.Close()
	e.api.Close()
	if body := scrape(); !strings.Contains(body, "\nws_connections 0\n") ||
		!strings.Contains(body, `http_requests_total{route="/ws/live",status="101"} 1`) {
		t.Error("closing the socket should only decrease the active subscription count")
	}
}
