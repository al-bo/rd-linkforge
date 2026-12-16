package rest

import (
	"log/slog"
	"net/http"
	"time"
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
