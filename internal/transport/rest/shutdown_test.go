package rest

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"testing"
	"time"
)

// The fixture isolates shutdown behavior from the unfinished API routes.
func startBlockedHTTPServer(t *testing.T) (*Server, func(), <-chan error) {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	s := NewServer(listener.Addr().String(), nil)
	s.listener = listener
	s.started = true
	s.serveDone = make(chan struct{})
	s.httpServer = &http.Server{
		ReadHeaderTimeout: time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(entered)
			select {
			case <-release:
			case <-r.Context().Done():
			}
			w.WriteHeader(http.StatusOK)
		}),
	}
	go func() {
		defer close(s.serveDone)
		if err := s.httpServer.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("Serve: %v", err)
		}
	}()
	t.Cleanup(func() {
		unblock()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := s.Shutdown(ctx); err != nil {
			t.Errorf("cleanup Shutdown: %v", err)
		}
	})

	result := make(chan error, 1)
	go func() {
		client := &http.Client{Timeout: 3 * time.Second}
		resp, err := client.Get("http://" + s.Addr() + "/")
		if err == nil {
			if resp.StatusCode != http.StatusOK {
				err = fmt.Errorf("status = %d, want 200", resp.StatusCode)
			}
			err = errors.Join(err, resp.Body.Close())
		}
		result <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("the request did not reach the handler")
	}

	return s, unblock, result
}

func TestShutdownDrainsActiveHTTPRequests(t *testing.T) {
	s, unblock, response := startBlockedHTTPServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- s.Shutdown(ctx) }()

	select {
	case err := <-stopped:
		t.Fatalf("Shutdown returned before the request completed: %v", err)
	case <-time.After(50 * time.Millisecond):
	}

	address := make(chan string, 1)
	go func() { address <- s.Addr() }()
	select {
	case <-address:
	case <-ctx.Done():
		t.Fatal("Shutdown held the mutex while waiting for the request")
	}

	unblock()
	if err := <-response; err != nil {
		t.Fatalf("the active request was interrupted: %v", err)
	}
	if err := <-stopped; err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func TestShutdownDeadlineClosesActiveHTTPRequests(t *testing.T) {
	s, _, response := startBlockedHTTPServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := s.Shutdown(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Shutdown = %v, want context.DeadlineExceeded", err)
	}
	select {
	case err := <-response:
		if err == nil {
			t.Fatal("the blocked request received a response after forced shutdown")
		}
	case <-time.After(time.Second):
		t.Fatal("the active connection was not closed")
	}
}

func TestShutdownImmediatelyAfterStart(t *testing.T) {
	for range 20 {
		s := NewServer("127.0.0.1:0", nil)
		if err := s.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		err := s.Shutdown(ctx)
		cancel()
		if err != nil {
			t.Fatal(err)
		}
		conn, err := net.DialTimeout("tcp", s.Addr(), time.Second)
		if err == nil {
			if closeErr := conn.Close(); closeErr != nil {
				t.Error(closeErr)
			}
			t.Fatal("the listener still accepts connections after Shutdown")
		}
		select {
		case <-s.serveDone:
		default:
			t.Fatal("the serving goroutine is still running after Shutdown")
		}
	}
}
