// Command linkforged serves the TCP resolver, REST API and live click stream.
package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/al-bo/rd-linkforge/internal/auth"
	"github.com/al-bo/rd-linkforge/internal/click"
	"github.com/al-bo/rd-linkforge/internal/config"
	"github.com/al-bo/rd-linkforge/internal/link"
	"github.com/al-bo/rd-linkforge/internal/observability"
	"github.com/al-bo/rd-linkforge/internal/store/mongodb"
	"github.com/al-bo/rd-linkforge/internal/store/postgres"
	"github.com/al-bo/rd-linkforge/internal/transport"
	"github.com/al-bo/rd-linkforge/internal/transport/rest"
	"github.com/al-bo/rd-linkforge/internal/transport/tcp"
	"github.com/al-bo/rd-linkforge/pkg/cache"
	"github.com/al-bo/rd-linkforge/pkg/shortid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// EnvLoader reads configuration values. Each run calls it synchronously;
// callers sharing it across runs must provide a concurrency-safe function.
type EnvLoader = func(string) (string, bool)

const (
	shutdownTimeout = 15 * time.Second
	cacheShards     = 32
	cacheTTL        = 5 * time.Minute
	tokenTTL        = 15 * time.Minute
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.LookupEnv, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, env EnvLoader, stderr io.Writer) (exitCode int) {
	if env == nil {
		env = os.LookupEnv
	}
	level := slog.LevelInfo

	if value, ok := env("LF_LOG_LEVEL"); ok && strings.TrimSpace(value) != "" {
		parsed, err := config.ParseLevel(value)
		if err != nil {
			logger := slog.New(slog.NewJSONHandler(stderr, nil))
			logger.ErrorContext(ctx, "invalid log level", slog.Any("error", fmt.Errorf("LF_LOG_LEVEL: %w", err)))
			return 2
		}
		level = parsed
	}
	h := slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: level})
	logger := slog.New(h)

	if len(args) > 0 {
		logger.ErrorContext(ctx, "linkforged does not accept arguments")
		return 2
	}

	cfg, err := config.NewEnvLoader(env).Load(ctx)
	if err != nil {
		if _, writeErr := fmt.Fprintf(stderr, "invalid configuration:\n%v\n", err); writeErr != nil {
			logger.ErrorContext(ctx, "write configuration error failed", slog.Any("error", writeErr))
		}
		return 1
	}

	pool, err := pgxpool.New(ctx, cfg.PGDSN)
	if err != nil {
		logger.ErrorContext(ctx, "connect to postgres: invalid connection configuration")
		return 1
	}
	defer func() {
		pool.Close()
		if exitCode == 0 {
			logger.Info("stopped")
		}
	}()

	pingErr := pool.Ping(ctx)

	if pingErr != nil {
		logger.ErrorContext(ctx, "connect to postgres:", slog.Any("error", pingErr))
		return 1
	}

	migrateErr := postgres.Migrate(ctx, pool)

	if migrateErr != nil {
		logger.ErrorContext(ctx, "migrate:", slog.Any("error", migrateErr))
		return 1
	}

	mongoClient, err := mongo.Connect(options.Client().ApplyURI(cfg.MongoURI))
	if err != nil {
		logger.ErrorContext(ctx, "connect to mongodb: invalid connection configuration")
		return 1
	}
	var stopApp func(context.Context) error
	defer func() {
		if err := shutdown(stopApp, mongoClient.Disconnect); err != nil {
			logger.ErrorContext(ctx, "shutdown:", slog.Any("error", err))
			exitCode = 1
		}
	}()

	if err := mongoClient.Ping(ctx, nil); err != nil {
		logger.ErrorContext(ctx, "connect to mongodb: ping failed")
		return 1
	}

	clickStore := mongodb.NewClickStore(mongoClient.Database("linkforge"))
	if err := clickStore.EnsureIndexes(ctx); err != nil {
		logger.ErrorContext(ctx, "connect to mongodb: ensure indexes failed")
		return 1
	}

	lru, err := cache.NewShardedLRU[string, link.Link](cfg.CacheSize, cacheShards, cache.WithTTL(cacheTTL))
	if err != nil {
		logger.ErrorContext(ctx, "cache failed:", slog.Any("error", err))
		return 1
	}

	metrics := observability.NewPrometheus()
	service := link.NewService(
		postgres.NewLinkStore(pool),
		link.WithCache(measuredCache{Cache: lru, metrics: metrics}),
		link.WithCodeGenerator(shortid.NewCodeGenerator(rand.Reader)),
	)

	tokens, err := auth.NewTokens([]byte(cfg.JWTSecret), tokenTTL)
	if err != nil {
		logger.ErrorContext(ctx, "jwt failed:", slog.Any("error", err))
		return 1
	}

	userStore := postgres.NewUserStore(pool)

	accounts := auth.NewService(userStore, tokens)
	counters := click.NewCounters()
	live := click.NewHub(click.WithHubMetrics(metrics))
	pipeline := click.NewPipeline(clickStore, click.WithMetrics(metrics), click.WithSink(storedClicks{counters, live}))
	pipeline.Start()

	mac := hmac.New(sha256.New, []byte(cfg.JWTSecret))
	mac.Write([]byte("ip-hash"))
	ipHashKey := mac.Sum(nil)

	tcpServer := tcp.NewServer(
		cfg.TCPAddr,
		service,
		tcp.WithLogger(logger),
	)

	restServer := rest.NewServer(
		cfg.HTTPAddr,
		service,
		rest.WithVerifier(tokens),
		rest.WithAccounts(accounts),
		rest.WithIngester(pipeline),
		rest.WithAggregator(counters),
		rest.WithPublisher(live),
		rest.WithMetrics(metrics),
		rest.WithIPHashKey(ipHashKey),
		rest.WithLogger(logger),
		rest.WithReadiness(func(ctx context.Context) error {
			return errors.Join(
				pool.Ping(ctx),
				mongoClient.Ping(ctx, nil),
			)
		}),
	)

	adminServer := rest.NewAdminServer(cfg.AdminAddr, metrics.Handler(), logger)
	servers := []transport.Server{tcpServer, restServer, adminServer}
	started := 0
	stopApp = func(shutdownCtx context.Context) error {
		// Stop all listeners before draining the click pipeline.
		var stopErr error
		for i := started - 1; i >= 0; i-- {
			stopErr = errors.Join(stopErr, servers[i].Shutdown(shutdownCtx))
		}
		stopErr = errors.Join(stopErr, pipeline.Shutdown(shutdownCtx))
		live.Close()
		counters.Close()
		return stopErr
	}

	for _, srv := range servers {
		if err := srv.Start(context.Background()); err != nil {
			logger.ErrorContext(ctx, "start listener:", slog.Any("error", err))
			return 1
		}
		started++
		logger.Info("listening", "addr", srv.Addr())
	}

	<-ctx.Done()
	return 0
}

// Both HTTP and TCP resolve links through the same cache.
type measuredCache struct {
	link.Cache
	metrics observability.Metrics
}

func (c measuredCache) Get(code string) (link.Link, bool) {
	l, hit := c.Cache.Get(code)
	c.metrics.ObserveCacheLookup(hit)
	return l, hit
}

// Both consumers see the same batches, only after MongoDB accepts them.
type storedClicks struct {
	counters click.BatchSink
	live     click.Publisher
}

func (s storedClicks) Add(batch []click.Click) {
	s.counters.Add(batch)
	for _, event := range batch {
		s.live.Publish(event)
	}
}

func shutdown(stopApp, disconnectMongo func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	var stopErr error
	if stopApp != nil {
		stopErr = stopApp(ctx)
	}
	if err := disconnectMongo(ctx); err != nil {
		// Driver errors can include the connection URI.
		stopErr = errors.Join(stopErr, errors.New("disconnect from mongodb: failed"))
	}
	return stopErr
}
