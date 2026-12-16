package rest

import "time"

// RequestMetrics receives route templates, never raw paths or query strings.
type RequestMetrics interface {
	ObserveRequest(route string, status int, d time.Duration)
}

func WithMetrics(m RequestMetrics) Option {
	return func(s *Server) { s.metrics = m }
}
