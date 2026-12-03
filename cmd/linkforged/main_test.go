package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/al-bo/rd-linkforge/internal/link"
	"github.com/al-bo/rd-linkforge/internal/store/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func daemonEnv(t *testing.T, overrides map[string]string) EnvLoader {
	t.Helper()
	values := map[string]string{
		"LF_PG_DSN":     "postgres://user:private-pg-password@localhost/linkforge",
		"LF_MONGO_URI":  "mongodb://user:private-mongo-password@localhost",
		"LF_JWT_SECRET": "private-jwt-secret-at-least-thirty-two-bytes",
	}
	for key, value := range overrides {
		values[key] = value
	}
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func requireNoCredentials(t *testing.T, output string, env EnvLoader) {
	t.Helper()
	for _, key := range []string{"LF_PG_DSN", "LF_MONGO_URI", "LF_JWT_SECRET"} {
		if value, ok := env(key); ok && value != "" && strings.Contains(output, value) {
			t.Errorf("stderr contains the value of %s", key)
		}
	}
	passwords := []string{"private-pg-password", "private-mongo-password"}
	if dsn, ok := env("LF_PG_DSN"); ok {
		if cfg, err := pgxpool.ParseConfig(dsn); err == nil && cfg.ConnConfig.Password != "" {
			passwords = append(passwords, cfg.ConnConfig.Password)
		}
	}
	for _, password := range passwords {
		if strings.Contains(output, password) {
			t.Error("stderr contains a database password")
		}
	}
}

// daemonPostgres gives each test its own schema, including the connections run
// creates. Other packages can truncate their test tables without affecting it.
func daemonPostgres(t *testing.T) (string, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("LF_TEST_PG_DSN")
	if dsn == "" {
		t.Skip("LF_TEST_PG_DSN is not set")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("invalid LF_TEST_PG_DSN")
	}
	t.Cleanup(admin.Close)
	schema := "linkforged_" + strings.ToLower(rand.Text())
	identifier := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+identifier); err != nil {
		t.Fatalf("create test schema: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if _, err := admin.Exec(cleanupCtx, "DROP SCHEMA "+identifier+" CASCADE"); err != nil {
			t.Errorf("drop test schema: %v", err)
		}
	})

	// Preserve all existing connection options for both supported DSN formats.
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		parsed, err := url.Parse(dsn)
		if err != nil {
			t.Fatal("invalid LF_TEST_PG_DSN URL")
		}
		query := parsed.Query()
		query.Set("search_path", schema)
		parsed.RawQuery = query.Encode()
		dsn = parsed.String()
	} else {
		dsn += " search_path=" + schema
	}
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal("invalid test schema connection configuration")
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatalf("connect to test schema: %v", err)
	}
	return dsn, pool
}

func TestRunUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		name     string
		args     []string
		env      map[string]string
		wantText string
	}{
		{"removed db flag", []string{"-db", "unused.jsonl"}, nil, "linkforged does not accept arguments"},
		{"unknown flag", []string{"-unknown"}, nil, "linkforged does not accept arguments"},
		{"positional argument", []string{"extra"}, nil, "linkforged does not accept arguments"},
		{"empty argument", []string{""}, nil, "linkforged does not accept arguments"},
		{"invalid log level", nil, map[string]string{"LF_LOG_LEVEL": "verbose"}, "invalid log level"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			env := daemonEnv(t, tc.env)
			var stderr bytes.Buffer
			code := run(ctx, tc.args, env, &stderr)
			if code != 2 || !strings.Contains(stderr.String(), tc.wantText) {
				t.Errorf("code=%d stderr=%q; want code 2 and %q", code, stderr.String(), tc.wantText)
			}
			requireNoCredentials(t, stderr.String(), env)
		})
	}
}

func TestRunInvalidConfiguration(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"LF_PG_DSN", ""},
		{"LF_MONGO_URI", ""},
		{"LF_JWT_SECRET", "too-short-secret"},
		{"LF_TCP_ADDR", "127.0.0.1:0"},
		{"LF_CACHE_SIZE", "0"},
	} {
		t.Run(tc.key, func(t *testing.T) {
			env := daemonEnv(t, map[string]string{tc.key: tc.value})
			var stderr bytes.Buffer
			code := run(t.Context(), nil, env, &stderr)
			if code != 1 || !strings.HasPrefix(stderr.String(), "invalid configuration:\n") || !strings.Contains(stderr.String(), tc.key) {
				t.Errorf("code=%d stderr=%q", code, stderr.String())
			}
			requireNoCredentials(t, stderr.String(), env)
		})
	}
}

func TestRunPostgresConnectionErrors(t *testing.T) {
	for _, tc := range []struct{ name, dsn string }{
		{"invalid URL", "postgres://user:private-pg-password@127.0.0.1:invalid/linkforge"},
		{"invalid keyword DSN", "host=127.0.0.1 user=postgres password='private-pg-password"},
		{"connection refused", "postgres://postgres:secret@127.0.0.1:1/x?connect_timeout=1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			env := daemonEnv(t, map[string]string{"LF_PG_DSN": tc.dsn})
			var stderr bytes.Buffer
			code := run(ctx, nil, env, &stderr)
			var record struct {
				Msg string `json:"msg"`
			}
			if err := json.Unmarshal(stderr.Bytes(), &record); err != nil {
				t.Fatalf("invalid JSON error log: %v", err)
			}
			if code != 1 || !strings.HasPrefix(record.Msg, "connect to postgres:") {
				t.Errorf("code=%d stderr=%q", code, stderr.String())
			}
			requireNoCredentials(t, stderr.String(), env)
		})
	}
}

func TestRunMigrationError(t *testing.T) {
	dsn, pool := daemonPostgres(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	// The existing table prevents creation of the required email index.
	if _, err := pool.Exec(ctx, "CREATE TABLE users (id bigint PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	env := daemonEnv(t, map[string]string{"LF_PG_DSN": dsn})
	var stderr bytes.Buffer
	code := run(ctx, nil, env, &stderr)
	var record struct {
		Msg string `json:"msg"`
	}
	if err := json.Unmarshal(stderr.Bytes(), &record); err != nil {
		t.Fatalf("invalid JSON error log: %v", err)
	}
	if code != 1 || !strings.HasPrefix(record.Msg, "migrate:") {
		t.Errorf("code=%d stderr=%q", code, stderr.String())
	}
	requireNoCredentials(t, stderr.String(), env)
}

func TestRunBusyAddress(t *testing.T) {
	dsn, pool := daemonPostgres(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	env := daemonEnv(t, map[string]string{"LF_PG_DSN": dsn, "LF_TCP_ADDR": listener.Addr().String()})
	var stderr bytes.Buffer
	code := run(ctx, nil, env, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "start resolver:") {
		t.Errorf("code=%d stderr=%q", code, stderr.String())
	}
	// run must have applied the migration to this initially empty schema.
	if _, err := postgres.NewLinkStore(pool).ByCode(ctx, "missing"); !errors.Is(err, link.ErrNotFound) {
		t.Errorf("ByCode after startup migration: %v; want ErrNotFound", err)
	}
	requireNoCredentials(t, stderr.String(), env)
}

// startupLog makes readiness observable without polling or racing log writes.
type startupLog struct {
	mu      sync.Mutex
	buffer  bytes.Buffer
	ready   chan struct{}
	started bool
	addr    string
}

func (l *startupLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, err := l.buffer.Write(p)
	var record struct {
		Msg  string `json:"msg"`
		Addr string `json:"addr"`
	}
	if json.Unmarshal(p, &record) == nil && record.Msg == "resolver started" && !l.started {
		l.addr, l.started = record.Addr, true
		close(l.ready)
	}
	return n, err
}

func (l *startupLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buffer.String()
}

func TestRunLifecycle(t *testing.T) {
	dsn, pool := daemonPostgres(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	store := postgres.NewLinkStore(pool)
	known, err := store.Create(ctx, link.Link{Code: "known", Target: "https://example.com/a", OwnerID: "u1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(ctx, link.Link{
		Code: "old", Target: "https://old.example", OwnerID: "u1",
		ExpiresAt: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC),
	}); err != nil {
		t.Fatal(err)
	}
	// Config rejects port zero, so reserve an address and release it before run.
	reservation, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := reservation.Addr().String()
	if err := reservation.Close(); err != nil {
		t.Fatal(err)
	}
	env := daemonEnv(t, map[string]string{"LF_PG_DSN": dsn, "LF_TCP_ADDR": addr, "LF_LOG_LEVEL": " DeBuG "})
	logs := &startupLog{ready: make(chan struct{})}
	done := make(chan struct{})
	var exitCode int
	go func() {
		exitCode = run(ctx, nil, env, logs)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("run did not finish after cancellation")
		}
	})
	select {
	case <-logs.ready:
	case <-done:
		t.Fatalf("run exited before startup: code=%d logs=%s", exitCode, logs.String())
	case <-time.After(3 * time.Second):
		t.Fatal("server did not become ready")
	}
	if logs.addr != addr {
		t.Fatalf("startup addr=%q, want %q", logs.addr, addr)
	}

	// Prime the cache, then delete the database row. Subsequent resolutions must
	// still succeed, demonstrating that run wired the cache into the service.
	conn, err := net.DialTimeout("tcp", logs.addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "RESOLVE known\n"); err != nil {
		t.Fatal(err)
	}
	if got, err := bufio.NewReader(conn).ReadString('\n'); err != nil || got != "OK https://example.com/a\n" {
		t.Fatalf("first resolution: %q, %v", got, err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, known.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ByCode(ctx, known.Code); !errors.Is(err, link.ErrNotFound) {
		t.Fatalf("ByCode after deletion = %v, want ErrNotFound", err)
	}

	var clients sync.WaitGroup
	for range 8 {
		clients.Add(1)
		go func() {
			defer clients.Done()
			conn, err := net.DialTimeout("tcp", logs.addr, time.Second)
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Error(err)
				return
			}
			reader := bufio.NewReader(conn)
			for _, tc := range []struct{ command, want string }{
				{"RESOLVE known", "OK https://example.com/a\n"},
				{"RESOLVE known", "OK https://example.com/a\n"},
				{"RESOLVE missing", "ERR not_found\n"},
				{"RESOLVE old", "ERR not_found\n"},
				{"PING", "PONG\n"},
			} {
				if _, err := fmt.Fprintln(conn, tc.command); err != nil {
					t.Error(err)
					return
				}
				if got, err := reader.ReadString('\n'); err != nil || got != tc.want {
					t.Errorf("%s: got %q, %v; want %q", tc.command, got, err, tc.want)
					return
				}
			}
		}()
	}
	clients.Wait()

	// Keep one accepted connection idle while cancellation initiates shutdown.
	idle, err := net.DialTimeout("tcp", logs.addr, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer idle.Close()
	if err := idle.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(idle, "PING\n"); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(idle)
	if got, err := reader.ReadString('\n'); err != nil || got != "PONG\n" {
		t.Fatalf("idle client handshake: %q, %v", got, err)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("run did not shut down promptly")
	}
	if exitCode != 0 || !strings.Contains(logs.String(), `"msg":"resolver stopped"`) {
		t.Errorf("code=%d logs=%s", exitCode, logs.String())
	}
	if _, err := reader.ReadByte(); !errors.Is(err, io.EOF) {
		t.Errorf("idle connection after shutdown: %v; want EOF", err)
	}
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		conn.Close()
		t.Error("server still accepts connections after run returns")
	}
	requireNoCredentials(t, logs.String(), env)
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if !json.Valid([]byte(line)) {
			t.Errorf("service emitted a non-JSON log: %q", line)
		}
	}
}
