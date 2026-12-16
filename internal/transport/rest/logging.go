package rest

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

// Use the same status, route template and elapsed time for logs and metrics.
func (s *Server) observeRequests(next http.Handler) http.Handler {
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
				// handleLive records the upgrade as soon as the handshake succeeds.
				return
			}
			status = http.StatusOK
		}
		s.recordRequest(r, route, status, time.Since(start))
	})
}

func (s *Server) recordRequest(r *http.Request, route string, status int, elapsed time.Duration) {
	if s.metrics != nil {
		s.metrics.ObserveRequest(route, status, elapsed)
	}

	level := slog.LevelInfo
	switch {
	case status >= 500:
		level = slog.LevelError
	case status >= 400:
		level = slog.LevelWarn
	}

	// A custom method is arbitrary client input, just like the URL and headers.
	method := r.Method
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
	default:
		method = "OTHER"
	}
	s.logger.LogAttrs(r.Context(), level, "http request",
		slog.String("method", method),
		slog.String("route", route),
		slog.Int("status", status),
		slog.Float64("duration_ms", float64(elapsed)/float64(time.Millisecond)),
	)
}
