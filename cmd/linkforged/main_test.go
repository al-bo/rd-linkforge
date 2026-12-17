package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"github.com/al-bo/rd-linkforge/internal/click"
	"github.com/al-bo/rd-linkforge/internal/store/mongodb"
	"github.com/al-bo/rd-linkforge/internal/store/postgres"
)

// logWatcher collects the log and closes ready when the log contains needle want times.
type logWatcher struct {
	mu     sync.Mutex
	buf    bytes.Buffer
	needle string
	want   int
	ready  chan struct{}
	fired  bool
}

func (w *logWatcher) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.buf.Write(p)
	if !w.fired && strings.Count(w.buf.String(), w.needle) >= w.want {
		w.fired = true
		close(w.ready)
	}

	return len(p), nil
}

func (w *logWatcher) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buf.String()
}

// freeAddr returns a local address that nothing listens on (the configuration refuses port 0).
func freeAddr() string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		panic(err)
	}
	defer ln.Close()

	return ln.Addr().String()
}

func testEnv(extra map[string]string) func(string) (string, bool) {
	env := map[string]string{
		"LF_PG_DSN":     "postgres://postgres:secret-password@127.0.0.1:1/linkforge?connect_timeout=1",
		"LF_MONGO_URI":  "mongodb://user:secret-password@127.0.0.1:1",
		"LF_JWT_SECRET": "0123456789abcdef0123456789abcdef",
		"LF_TCP_ADDR":   freeAddr(),
		"LF_HTTP_ADDR":  freeAddr(),
		"LF_ADMIN_ADDR": freeAddr(),
	}
	for k, v := range extra {
		env[k] = v
	}

	return func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	}
}

func TestRunStartupErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		env  map[string]string
		want int
		text string
	}{
		"extra argument":   {[]string{"-db", "x"}, nil, 2, ""},
		"bad log level":    {nil, map[string]string{"LF_LOG_LEVEL": "loud"}, 2, "LF_LOG_LEVEL"},
		"bad config":       {nil, map[string]string{"LF_JWT_SECRET": "short"}, 1, "LF_JWT_SECRET"},
		"postgres is down": {nil, nil, 1, "postgres"},
	} {
		t.Run(name, func(t *testing.T) {
			var stderr bytes.Buffer
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()

			if code := run(ctx, tc.args, testEnv(tc.env), &stderr); code != tc.want || !strings.Contains(stderr.String(), tc.text) {
				t.Fatalf("exit code %d, stderr %q; want %d and %q", code, stderr.String(), tc.want, tc.text)
			}
			if strings.Contains(stderr.String(), "secret-password") {
				t.Errorf("stderr leaks a credential: %q", stderr.String())
			}
			if !json.Valid(stderr.Bytes()) {
				t.Error("expected a single JSON error record")
			}
		})
	}
}

func TestRunServesTheWholeService(t *testing.T) {
	dsn, mongoURI := os.Getenv("LF_TEST_PG_DSN"), os.Getenv("LF_TEST_MONGO_URI")
	if dsn == "" || mongoURI == "" {
		t.Skip("LF_TEST_PG_DSN and LF_TEST_MONGO_URI are not set")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := postgres.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `TRUNCATE links, users RESTART IDENTITY`); err != nil {
		t.Fatal(err)
	}
	mongoClient, err := mongo.Connect(options.Client().ApplyURI(mongoURI))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mongoClient.Disconnect(context.Background()) }()
	db := mongoClient.Database("linkforge")
	if err := db.Collection("clicks").Drop(ctx); err != nil {
		t.Fatal(err)
	}

	env := testEnv(map[string]string{"LF_PG_DSN": dsn, "LF_MONGO_URI": mongoURI})
	httpAddr, _ := env("LF_HTTP_ADDR")
	tcpAddr, _ := env("LF_TCP_ADDR")
	adminAddr, _ := env("LF_ADMIN_ADDR")
	logs := &logWatcher{needle: `"msg":"listening"`, want: 3, ready: make(chan struct{})}
	exit := make(chan int, 1)
	go func() { exit <- run(ctx, nil, env, logs) }()

	select {
	case <-logs.ready:
	case code := <-exit:
		t.Fatalf("run ended with %d: %s", code, logs.String())
	case <-time.After(10 * time.Second):
		t.Fatal("the servers did not start")
	}

	api := "http://" + httpAddr
	call := func(method, path, body, token string) (int, map[string]any) {
		t.Helper()

		req, _ := http.NewRequest(method, api+path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode == 302 {
			out = map[string]any{"location": resp.Header.Get("Location")}
		}

		return resp.StatusCode, out
	}

	if status, _ := call("GET", "/readyz", "", ""); status != 200 {
		t.Fatalf("readyz = %d: both databases are up", status)
	}
	if status, _ := call("POST", "/api/v1/links", `{"target":"https://example.com/page"}`, ""); status != 401 {
		t.Fatalf("a request without a token got %d, want 401", status)
	}

	credentials := `{"email":"ann@example.com","password":"correct horse"}`
	if status, body := call("POST", "/api/v1/auth/register", credentials, ""); status != 201 || body["email"] != "ann@example.com" {
		t.Fatalf("register = %d %v", status, body)
	}
	status, login := call("POST", "/api/v1/auth/login", credentials, "")
	token, _ := login["access_token"].(string)
	if status != 200 || token == "" {
		t.Fatalf("login = %d %v", status, login)
	}
	status, created := call("POST", "/api/v1/links", `{"target":"https://example.com/page"}`, token)
	code, _ := created["code"].(string)
	if status != 201 || len(code) != 6 {
		t.Fatalf("create = %d %v", status, created)
	}

	for i := 0; i < 3; i++ {
		if status, got := call("GET", "/"+code, "", ""); status != 302 || got["location"] != "https://example.com/page" {
			t.Fatalf("redirect = %d %v", status, got)
		}
	}

	conn, err := net.DialTimeout("tcp", tcpAddr, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = io.WriteString(conn, "RESOLVE "+code+"\n")
	if got, err := bufio.NewReader(conn).ReadString('\n'); err != nil || strings.TrimSpace(got) != "OK https://example.com/page" {
		t.Errorf("TCP resolver = %q, %v", got, err)
	}
	conn.Close()

	// The clicks travel through the pipeline: they reach the counters within its flush interval.
	var total float64
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && total < 3; <-time.After(100 * time.Millisecond) {
		_, series := call("GET", "/api/v1/links/"+code+"/stats", "", token)
		total = 0
		buckets, _ := series["buckets"].([]any)
		for _, b := range buckets {
			total += b.(map[string]any)["clicks"].(float64)
		}
	}
	if total != 3 {
		t.Errorf("the statistics show %v clicks, want 3", total)
	}

	resp, err := http.Get("http://" + adminAddr + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("metrics: status=%d error=%v", resp.StatusCode, err)
	}
	for _, sample := range []string{
		`http_requests_total{route="/{code}",status="302"} 3`,
		`http_requests_total{route="/api/v1/links",status="201"} 1`,
		"cache_misses_total 1", "click_queue_depth 0", "clicks_dropped_total 0",
	} {
		if !strings.Contains(string(body), "\n"+sample+"\n") {
			t.Errorf("missing sample %s", sample)
		}
	}
	if strings.Contains(string(body), token) || strings.Contains(string(body), "/"+code) {
		t.Error("metrics leaked the token or the short code")
	}
	accessLog := logs.String()
	if strings.Count(accessLog, `"route":"/{code}","status":302`) != 3 {
		t.Error("expected three redirects logged with the route template")
	}
	for _, secret := range []string{token, "/" + code, "ann@example.com", "correct horse", "https://example.com/page", dsn, mongoURI} {
		if strings.Contains(accessLog, secret) {
			t.Error("daemon logs leaked request data or credentials")
		}
	}

	cancel()
	select {
	case code := <-exit:
		if code != 0 {
			t.Fatalf("exit code %d: %s", code, logs.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("run did not return after cancel")
	}
	if conn, err := net.DialTimeout("tcp", adminAddr, time.Second); err == nil {
		conn.Close()
		t.Error("admin listener still open after shutdown")
	}

	saved, err := mongodb.NewClickStore(db).Range(context.Background(), code,
		click.Window{From: time.Now().Add(-time.Hour), To: time.Now().Add(time.Hour)})
	if err != nil || len(saved) != 3 {
		t.Errorf("MongoDB holds %d clicks (%v), want 3: the shutdown must write the queued clicks", len(saved), err)
	}
}

func TestBusyAdminPortClosesOtherListeners(t *testing.T) {
	dsn, mongoURI := os.Getenv("LF_TEST_PG_DSN"), os.Getenv("LF_TEST_MONGO_URI")
	if dsn == "" || mongoURI == "" {
		t.Skip("LF_TEST_PG_DSN and LF_TEST_MONGO_URI are not set")
	}
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	env := testEnv(map[string]string{
		"LF_PG_DSN": dsn, "LF_MONGO_URI": mongoURI,
		"LF_ADMIN_ADDR": busy.Addr().String(),
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var log bytes.Buffer
	if code := run(ctx, nil, env, &log); code != 1 || !strings.Contains(log.String(), "start listener:") {
		t.Fatalf("expected startup failure on the admin port, exit code %d", code)
	}
	for _, name := range []string{"LF_TCP_ADDR", "LF_HTTP_ADDR"} {
		addr, _ := env(name)
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatalf("%s still occupied: %v", name, err)
		}
		ln.Close()
	}
}
