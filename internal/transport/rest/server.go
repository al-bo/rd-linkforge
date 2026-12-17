// Package rest exposes the HTTP API for links, accounts and click statistics.
package rest

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/al-bo/rd-linkforge/internal/auth"
	"github.com/al-bo/rd-linkforge/internal/click"
	"github.com/al-bo/rd-linkforge/internal/link"
	"github.com/al-bo/rd-linkforge/internal/transport"
)

var ErrStarted = errors.New("rest: server was already started")

var _ transport.Server = (*Server)(nil)

// Accounts is what the server needs to register and log users in. *auth.Service satisfies it.
// Implementations must support concurrent calls.
type Accounts interface {
	Register(ctx context.Context, c auth.Credentials) (auth.User, error)
	Login(ctx context.Context, c auth.Credentials) (auth.Token, error)
}

// Option configures a Server before use. Nil values are ignored. Options must
// not be applied concurrently to the same Server or while it is serving requests.
type Option func(*Server)

// WithVerifier sets what checks the access tokens. Without it no token is accepted.
func WithVerifier(v auth.Verifier) Option {
	return func(s *Server) {
		if v != nil {
			s.verifier = v
		}
	}
}

// WithAccounts adds the routes of registration and login. Without it they do not exist.
func WithAccounts(a Accounts) Option {
	return func(s *Server) {
		if a != nil {
			s.accounts = a
		}
	}
}

// WithReadiness sets the check that /readyz runs. Default: the server is always ready.
func WithReadiness(check func(ctx context.Context) error) Option {
	return func(s *Server) {
		if check != nil {
			s.isReady = check
		}
	}
}

// WithIngester sets where the redirect hands the clicks. Default: click.NoopIngester.
func WithIngester(i click.Ingester) Option {
	return func(s *Server) {
		if i != nil {
			s.clicks = i
		}
	}
}

// WithAggregator sets where the statistics come from. Default: click.NoopAggregator.
func WithAggregator(a click.Aggregator) Option {
	return func(s *Server) {
		if a != nil {
			s.statistic = a
		}
	}
}

// WithIPHashKey sets the key of the hash of the client address.
// The server keeps its own copy of the key.
func WithIPHashKey(key []byte) Option {
	return func(s *Server) {
		if key != nil {
			s.hashKey = bytes.Clone(key)
		}
	}
}

// WithClock replaces the time source so that tests can control time. Default: time.Now.
func WithClock(now func() time.Time) Option {
	return func(s *Server) {
		if now != nil {
			s.clock = now
		}
	}
}

// WithLogger sets the logger. Default: a logger that discards everything.
func WithLogger(l *slog.Logger) Option {
	return func(s *Server) {
		if l != nil {
			s.logger = l
		}
	}
}

// Server exposes the REST API. It is safe for concurrent use when its supplied
// dependencies are safe for concurrent use. Configure it before serving requests.
// A Server must not be copied after first use.
type Server struct {
	addr       string
	admin      http.Handler
	metrics    RequestMetrics
	links      link.Shortener
	verifier   auth.Verifier
	accounts   Accounts
	isReady    func(context.Context) error
	clicks     click.Ingester
	statistic  click.Aggregator
	live       *liveStream
	hashKey    []byte
	clock      func() time.Time
	logger     *slog.Logger
	mu         sync.Mutex
	httpServer *http.Server
	listener   net.Listener
	serveDone  chan struct{}
	started    bool
	closed     bool
}

// NewServer configures a server without starting a listener.
func NewServer(addr string, links link.Shortener, opts ...Option) *Server {
	s := &Server{
		addr:      addr,
		links:     links,
		isReady:   func(context.Context) error { return nil },
		clicks:    click.NoopIngester{},
		statistic: click.NoopAggregator{},
		clock:     time.Now,
		logger:    slog.New(slog.DiscardHandler),
	}

	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}

	return s
}

// Handler returns the routes, so that they can be tested without a network.
func (s *Server) Handler() http.Handler {
	if s.admin != nil {
		return securityHeaders(s.admin)
	}
	router := chi.NewRouter()
	router.Use(securityHeaders, s.observeRequests)

	notFound := func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "route not found")
	}
	router.NotFound(notFound)
	// The API contract uses 404 for unsupported methods as well as unknown paths.
	router.MethodNotAllowed(notFound)

	router.Get(routeHealthz, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	router.Get(routeReadyz, func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		err := s.isReady(ctx)

		if err == nil {
			writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
		} else {
			s.logger.ErrorContext(ctx, "readiness check failed", transport.ErrorAttr(err))
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		}
	})

	s.registerDocs(router)
	registerUI(router)
	if s.live != nil {
		router.Get(routeLive, s.handleLive)
	}

	router.With(requestDeadline).Get(routeRedirect, s.handleRedirect)

	router.Route("/api/v1", func(api chi.Router) {
		api.Use(requestDeadline)
		if s.accounts != nil {
			api.Post(routeRegister, s.handleRegister)
			api.Post(routeLogin, s.handleLogin)
		}

		api.Group(func(r chi.Router) {
			r.Use(s.authMiddleware)

			r.Post(routeLinks, s.handleCreateLink)
			r.Get(routeLinks, s.handleListLinks)
			r.Get(routeLink, s.handleGetLink)
			r.Delete(routeLink, s.handleDeleteLink)
			r.Get(routeLinkStats, s.handleLinkStats)
			r.Get(routeTopStats, s.handleTopStats)
		})
	})

	return router
}

func (s *Server) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		s.logger.ErrorContext(ctx, "rest:", slog.Any("error", err))

		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.started || s.closed {
		s.logger.ErrorContext(ctx, "rest:", slog.Any("error", ErrStarted))
		return ErrStarted
	}

	lc := net.ListenConfig{}
	listener, err := lc.Listen(ctx, "tcp", s.addr)

	if err != nil {
		s.logger.ErrorContext(ctx, "rest:", slog.Any("error", err))
		return err
	}

	serv := http.Server{
		Addr:              s.addr,
		Handler:           s.Handler(),
		IdleTimeout:       60 * time.Second,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
	if s.admin != nil {
		// A long profile must leave time for the public listeners and click queue to drain.
		adminCtx, cancel := context.WithCancel(context.Background())
		serv.BaseContext = func(net.Listener) context.Context { return adminCtx }
		serv.RegisterOnShutdown(cancel)
	}

	s.httpServer = &serv
	s.listener = listener
	done := make(chan struct{})
	s.serveDone = done

	s.started = true

	go func() {
		defer close(done)
		err := serv.Serve(listener)

		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			s.logger.ErrorContext(ctx, "rest:", slog.Any("error", err))
		}
	}()

	return nil
}

func (s *Server) Addr() string {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.listener != nil {
		return s.listener.Addr().String()
	}

	return s.addr
}

// Shutdown stops accepting connections and waits for active requests. If the
// context expires, it closes the remaining connections. Repeated calls are safe.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	if !s.closed && s.live != nil {
		// net/http does not close hijacked WebSocket connections.
		close(s.live.stop)
		if s.live.active == 0 {
			close(s.live.done)
		}
	}
	s.closed = true
	server, done := s.httpServer, s.serveDone
	s.mu.Unlock()

	var err error
	if server != nil {
		err = server.Shutdown(ctx)
		if err != nil {
			if closeErr := server.Close(); closeErr != nil {
				s.logger.ErrorContext(ctx, "rest: close connections", slog.Any("error", closeErr))
			}
		}
		<-done
	}
	if s.live != nil {
		select {
		case <-s.live.done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	return err
}
