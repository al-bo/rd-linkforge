// Command linkforged serves a JSON Lines link database over TCP.
package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/al-bo/rd-linkforge/internal/config"
	"github.com/al-bo/rd-linkforge/internal/link"
	"github.com/al-bo/rd-linkforge/internal/store/mongodb"
	"github.com/al-bo/rd-linkforge/internal/store/postgres"
	"github.com/al-bo/rd-linkforge/internal/transport"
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
	cacheTTL        = 5 * time.Minute
	tokenTTL        = 15 * time.Minute
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.LookupEnv, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, env EnvLoader, stderr io.Writer) int {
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
	defer pool.Close()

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
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		if err := mongoClient.Disconnect(closeCtx); err != nil {
			logger.ErrorContext(closeCtx, "disconnect from mongodb: failed")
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

	lru, err := cache.NewLRU[string, link.Link](cfg.CacheSize, cache.WithTTL(cacheTTL))
	if err != nil {
		logger.ErrorContext(ctx, "cache failed:", slog.Any("error", err))
		return 1
	}

	service := link.NewService(
		postgres.NewLinkStore(pool),
		link.WithCache(lru),
		link.WithCodeGenerator(shortid.NewCodeGenerator(rand.Reader)),
	)

	var srv transport.Server = tcp.NewServer(
		cfg.TCPAddr,
		service,
		tcp.WithLogger(logger),
	)

	startErr := srv.Start(context.Background())

	if startErr != nil {
		logger.ErrorContext(ctx, "start resolver:", slog.Any("error", startErr))
		return 1
	}

	logger.Info("resolver started",
		"addr", srv.Addr(),
	)

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		shutdownTimeout,
	)
	defer cancel()
	shutDownErr := srv.Shutdown(shutdownCtx)

	if shutDownErr != nil {
		logger.ErrorContext(shutdownCtx, "stop resolver:", slog.Any("error", shutDownErr))

		return 1
	}

	logger.Info("resolver stopped")
	return 0
}
