package rest

import (
	"log/slog"
	"net/http"
	"net/http/pprof"
)

// NewAdminServer serves diagnostics on a dedicated listener and mux.
func NewAdminServer(addr string, metrics http.Handler, logger *slog.Logger) *Server {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", metrics)

	// Index also serves named runtime profiles such as heap and goroutine.
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)

	s := NewServer(addr, nil, WithLogger(logger))
	s.admin = mux
	return s
}
