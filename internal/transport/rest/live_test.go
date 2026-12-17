package rest

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/al-bo/rd-linkforge/internal/auth"
	"github.com/al-bo/rd-linkforge/internal/click"
)

func dialLive(t *testing.T, base string) *websocket.Conn {
	t.Helper()
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(base, "http")+"/ws/live", http.Header{"Origin": {base}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return conn
}

func sendLiveAuth(t *testing.T, conn *websocket.Conn, token string) {
	t.Helper()
	if err := conn.WriteJSON(map[string]string{"Authorization": "Bearer " + token}); err != nil {
		t.Fatal(err)
	}
}

func expectReady(t *testing.T, conn *websocket.Conn) {
	t.Helper()
	var msg map[string]string
	if err := conn.ReadJSON(&msg); err != nil || msg["type"] != "ready" || len(msg) != 1 {
		t.Fatalf("ready = %v, error = %v", msg, err)
	}
}

func expectClose(t *testing.T, conn *websocket.Conn, code int) {
	t.Helper()
	_, _, err := conn.ReadMessage()
	if !websocket.IsCloseError(err, code) {
		t.Fatalf("expected close %d, got %v", code, err)
	}
}

func TestLiveClickPrivacy(t *testing.T) {
	hub := click.NewHub()
	defer hub.Close()
	tokens, err := auth.NewTokens([]byte(strings.Repeat("k", 32)), 15*time.Minute, auth.WithTokenClock(func() time.Time { return epoch }))
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, WithPublisher(hub), WithVerifier(tokens))
	open := func(id string) *websocket.Conn {
		token, err := tokens.Issue(t.Context(), auth.User{ID: id})
		if err != nil {
			t.Fatal(err)
		}
		conn := dialLive(t, e.api.URL)
		sendLiveAuth(t, conn, token.Value)
		expectReady(t, conn)
		return conn
	}

	a1, a2, b := open("a"), open("a"), open("b")
	local := time.FixedZone("test", 7200)
	for _, id := range []string{"a", "b"} {
		hub.Publish(click.Click{OwnerID: id, Code: "link-" + id, At: epoch.In(local), IPHash: "secret", Referer: "private", UserAgent: "private"})
	}
	for conn, id := range map[*websocket.Conn]string{a1: "a", a2: "a", b: "b"} {
		var event map[string]string
		if err := conn.ReadJSON(&event); err != nil {
			t.Fatal(err)
		}
		if len(event) != 2 || event["code"] != "link-"+id || event["at"] != epoch.Format(time.RFC3339Nano) {
			t.Fatalf("unexpected event for %s: %v", id, event)
		}
	}
	sendLiveAuth(t, a1, "another-token")
	expectClose(t, a1, websocket.ClosePolicyViolation)
	hub.Close()
	expectClose(t, a2, websocket.CloseGoingAway)
	expectClose(t, b, websocket.CloseGoingAway)
}

func TestRedirectCarriesOwnerOnlyForSuccessfulClicks(t *testing.T) {
	e := newEnv(t)
	e.create("owner", `{"target":"https://go.dev","alias":"live","expires_at":"2030-01-02T10:31:00Z"}`)
	if got := e.do("GET", "/live", "", ""); got.status != 302 {
		t.Fatalf("redirect = %d", got.status)
	}
	e.do("GET", "/missing", "", "").wantError(t, 404, "not_found")
	e.now = epoch.Add(time.Hour)
	e.do("GET", "/live", "", "").wantError(t, 410, "expired")
	got := e.clicks.got()
	if len(got) != 1 || got[0].OwnerID != "owner" || got[0].Code != "live" {
		t.Fatalf("clicks = %+v", got)
	}
}

type liveVerifier struct{ ttl time.Duration }

func (v liveVerifier) Verify(_ context.Context, token string) (auth.Claims, error) {
	if token != "valid" {
		return auth.Claims{}, auth.ErrInvalidToken
	}
	return auth.Claims{UserID: "a", ExpiresAt: time.Now().Add(v.ttl)}, nil
}

func TestLiveRejectsInvalidFirstMessages(t *testing.T) {
	hub := click.NewHub()
	defer hub.Close()
	e := newEnv(t, WithPublisher(hub), WithClock(time.Now), WithVerifier(liveVerifier{time.Hour}))
	for name, payload := range map[string]string{
		"malformed":    `{`,
		"missing":      `{}`,
		"wrong scheme": `{"Authorization":"Basic valid"}`,
		"wrong token":  `{"Authorization":"Bearer invalid"}`,
		"extra owner":  `{"Authorization":"Bearer valid","ownerID":"other"}`,
	} {
		t.Run(name, func(t *testing.T) {
			conn := dialLive(t, e.api.URL)
			if err := conn.WriteMessage(websocket.TextMessage, []byte(payload)); err != nil {
				t.Fatal(err)
			}
			expectClose(t, conn, websocket.ClosePolicyViolation)
		})
	}
	binary := dialLive(t, e.api.URL)
	if err := binary.WriteMessage(websocket.BinaryMessage, []byte(`{"Authorization":"Bearer valid"}`)); err != nil {
		t.Fatal(err)
	}
	expectClose(t, binary, websocket.ClosePolicyViolation)
	big := dialLive(t, e.api.URL)
	if err := big.WriteMessage(websocket.TextMessage, []byte(strings.Repeat("x", liveMaxMessage+1))); err != nil {
		t.Fatal(err)
	}
	expectClose(t, big, websocket.CloseMessageTooBig)
}

func TestLiveHandshake(t *testing.T) {
	hub := click.NewHub()
	defer hub.Close()
	e := newEnv(t, WithPublisher(hub))
	endpoint := "ws" + strings.TrimPrefix(e.api.URL, "http") + "/ws/live"
	for _, tc := range []struct {
		origin, query string
		want          int
	}{
		{"https://other.example", "", 403},
		{"null", "", 403},
		{"https" + strings.TrimPrefix(e.api.URL, "http"), "", 403},
		{e.api.URL, "?token=not-accepted", 400},
	} {
		conn, resp, err := websocket.DefaultDialer.Dial(endpoint+tc.query, http.Header{"Origin": {tc.origin}})
		if conn != nil {
			_ = conn.Close()
		}
		if resp != nil {
			resp.Body.Close()
		}
		if err == nil || resp == nil || resp.StatusCode != tc.want {
			t.Fatalf("handshake with %+v = %v, %v", tc, resp, err)
		}
	}
}

func TestLiveTokenExpiry(t *testing.T) {
	hub := click.NewHub()
	defer hub.Close()
	for _, ttl := range []time.Duration{-time.Second, 200 * time.Millisecond} {
		e := newEnv(t, WithPublisher(hub), WithClock(time.Now), WithVerifier(liveVerifier{ttl}))
		conn := dialLive(t, e.api.URL)
		sendLiveAuth(t, conn, "valid")
		if ttl > 0 {
			expectReady(t, conn)
		}
		expectClose(t, conn, websocket.ClosePolicyViolation)
	}
}

func TestLiveAuthTimeout(t *testing.T) {
	t.Parallel()
	hub := click.NewHub()
	defer hub.Close()
	e := newEnv(t, WithPublisher(hub), WithClock(time.Now), WithVerifier(liveVerifier{time.Minute}))
	conn, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(e.api.URL, "http")+"/ws/live", http.Header{"Authorization": {"Bearer valid"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	defer conn.Close()
	if err := conn.SetReadDeadline(time.Now().Add(liveAuthTimeout + 2*time.Second)); err != nil {
		t.Fatal(err)
	}
	hub.Publish(click.Click{OwnerID: "a", Code: "private"})
	expectClose(t, conn, websocket.ClosePolicyViolation)
}

func TestLiveShutdown(t *testing.T) {
	hub := click.NewHub()
	defer hub.Close()
	s := NewServer("127.0.0.1:0", nil, WithPublisher(hub), WithVerifier(liveVerifier{time.Minute}))
	if err := s.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown(context.Background()) })
	base := "http://" + s.Addr()
	dropped := dialLive(t, base)
	sendLiveAuth(t, dropped, "valid")
	expectReady(t, dropped)
	if err := dropped.Close(); err != nil {
		t.Fatal(err)
	}
	conn := dialLive(t, base)
	sendLiveAuth(t, conn, "valid")
	expectReady(t, conn)
	pending := dialLive(t, base)

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	if err := s.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	expectClose(t, pending, websocket.CloseGoingAway)
	expectClose(t, conn, websocket.CloseGoingAway)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.live.active != 0 || s.live.pending != 0 {
		t.Fatalf("active = %d, pending = %d", s.live.active, s.live.pending)
	}
}
