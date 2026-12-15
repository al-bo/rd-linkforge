package rest

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// NewAdminServer uses the same HTTP lifecycle with a dedicated, private mux.
func NewAdminServer(addr string, metrics http.Handler, logger *slog.Logger) *Server {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", metrics)
	s := NewServer(addr, nil, WithLogger(logger))
	s.admin = mux
	return s
}

// RequestMetrics receives route templates, never raw paths or query strings.
type RequestMetrics interface {
	ObserveRequest(route string, status int, d time.Duration)
}

func WithMetrics(m RequestMetrics) Option {
	return func(s *Server) { s.metrics = m }
}

func (s *Server) measureRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		// Preserve http.Hijacker for Gorilla's WebSocket upgrade.
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)

		route := chi.RouteContext(r.Context()).RoutePattern()
		if route == "" {
			route = "unmatched"
		}
		status := ww.Status()
		if status == 0 {
			if route == routeLive {
				// Successful upgrades write directly to the socket in handleLive.
				return
			}
			status = http.StatusOK
		}
		s.metrics.ObserveRequest(route, status, time.Since(start))
	})
}
