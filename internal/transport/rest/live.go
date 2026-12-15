package rest

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/al-bo/rd-linkforge/internal/auth"
	"github.com/al-bo/rd-linkforge/internal/click"
)

const (
	liveAuthTimeout  = 5 * time.Second
	liveWriteTimeout = 3 * time.Second
	livePingInterval = 25 * time.Second
	liveMaxMessage   = 4096
	liveMaxPending   = 32
	liveMaxClients   = 512
)

type liveStream struct {
	publisher click.Publisher
	stop      chan struct{}
	done      chan struct{}
	// Server.mu guards admission and the last handler's notification to Shutdown.
	active  int
	pending int
}

type liveClick struct {
	Code string    `json:"code"`
	At   time.Time `json:"at"`
}

// WithPublisher enables GET /ws/live. The publisher must be safe for concurrent use.
func WithPublisher(p click.Publisher) Option {
	return func(s *Server) {
		if p != nil {
			s.live = &liveStream{publisher: p, stop: make(chan struct{}), done: make(chan struct{})}
		}
	}
}

func sameOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true // Non-browser clients may omit Origin.
	}
	scheme := "http://"
	if r.TLS != nil {
		scheme = "https://"
	}
	return len(origins) == 1 && strings.EqualFold(origins[0], scheme+r.Host)
}

func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	if r.URL.RawQuery != "" {
		writeError(w, http.StatusBadRequest, "validation_failed", "unexpected query parameters")
		return
	}

	// Register before the upgrade so Shutdown also waits for handshakes.
	live := s.live
	s.mu.Lock()
	if s.closed || live.pending >= liveMaxPending || live.active >= liveMaxClients {
		s.mu.Unlock()
		http.Error(w, "stream unavailable", http.StatusServiceUnavailable)
		return
	}
	live.active++
	live.pending++
	s.mu.Unlock()
	pending := true
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if pending {
			live.pending--
		}
		live.active--
		if s.closed && live.active == 0 {
			close(live.done)
		}
	}()

	upgrader := websocket.Upgrader{HandshakeTimeout: liveAuthTimeout, CheckOrigin: sameOrigin}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	if s.metrics != nil {
		s.metrics.ObserveRequest(routeLive, http.StatusSwitchingProtocols, time.Since(start))
	}

	first := make(chan string, 1)
	disconnected := make(chan struct{})
	go readLive(conn, first, disconnected)
	defer func() {
		_ = conn.Close()
		<-disconnected
	}()

	claims, ok := s.authenticateLive(r.Context(), conn, first)
	if !ok {
		return
	}
	s.mu.Lock()
	live.pending--
	pending = false
	s.mu.Unlock()

	events, unsubscribe := live.publisher.Subscribe(r.Context(), claims.UserID)
	defer unsubscribe()
	s.streamClicks(conn, claims.ExpiresAt, events, disconnected)
}

func (s *Server) authenticateLive(ctx context.Context, conn *websocket.Conn, first <-chan string) (auth.Claims, bool) {
	ctx, cancel := context.WithTimeout(ctx, liveAuthTimeout)
	defer cancel()
	select {
	case <-s.live.stop:
		closeLive(conn, websocket.CloseGoingAway, "server stopping")
		return auth.Claims{}, false
	case authorization := <-first:
		claims, err := s.verifyBearer(ctx, authorization)
		if err == nil && ctx.Err() == nil && claims.ExpiresAt.After(s.clock()) {
			return claims, true
		}
	case <-ctx.Done():
	}
	closeLive(conn, websocket.ClosePolicyViolation, "unauthorized")
	return auth.Claims{}, false
}

func readAuthorization(conn *websocket.Conn) string {
	kind, data, err := conn.ReadMessage()
	if err != nil || kind != websocket.TextMessage {
		return ""
	}
	var msg map[string]string
	if json.Unmarshal(data, &msg) != nil || len(msg) != 1 {
		return ""
	}
	return msg["Authorization"]
}

// Gorilla processes control frames while reading. Keep the sole reader alive
// after authentication so disconnects and pongs are noticed even without clicks.
func readLive(conn *websocket.Conn, first chan<- string, disconnected chan<- struct{}) {
	defer close(disconnected)
	conn.SetReadLimit(liveMaxMessage)
	authorization := readAuthorization(conn)
	first <- authorization
	if authorization == "" {
		return
	}

	refresh := func(string) error {
		return conn.SetReadDeadline(time.Now().Add(2 * livePingInterval))
	}
	conn.SetPongHandler(refresh)
	if err := refresh(""); err != nil {
		return
	}
	if _, _, err := conn.NextReader(); err == nil {
		closeLive(conn, websocket.ClosePolicyViolation, "stream is read-only")
	}
}

func (s *Server) streamClicks(conn *websocket.Conn, expiresAt time.Time, events <-chan click.Click, disconnected <-chan struct{}) {
	expiry := time.NewTimer(expiresAt.Sub(s.clock()))
	defer expiry.Stop()
	ping := time.NewTicker(livePingInterval)
	defer ping.Stop()

	// Subscribe before acknowledging so a redirect immediately after ready is observed.
	if err := writeLive(conn, map[string]string{"type": "ready"}); err != nil {
		return
	}
	for {
		select {
		case <-disconnected:
			return
		case <-s.live.stop:
			closeLive(conn, websocket.CloseGoingAway, "server stopping")
			return
		case <-expiry.C:
			closeLive(conn, websocket.ClosePolicyViolation, "token expired")
			return
		case <-ping.C:
			if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(liveWriteTimeout)); err != nil {
				return
			}
		case event, ok := <-events:
			if !ok {
				closeLive(conn, websocket.CloseGoingAway, "stream closed")
				return
			}
			// The timer and a queued click may both be ready.
			if !s.clock().Before(expiresAt) {
				closeLive(conn, websocket.ClosePolicyViolation, "token expired")
				return
			}
			if err := writeLive(conn, liveClick{Code: event.Code, At: event.At.UTC()}); err != nil {
				return
			}
		}
	}
}

func writeLive(conn *websocket.Conn, v any) error {
	if err := conn.SetWriteDeadline(time.Now().Add(liveWriteTimeout)); err != nil {
		return err
	}
	return conn.WriteJSON(v)
}

func closeLive(conn *websocket.Conn, code int, reason string) {
	_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
}
