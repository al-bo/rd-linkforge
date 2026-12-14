package click

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestHubIsolatesOwnersAndSlowSubscribers(t *testing.T) {
	hub := NewHub()
	defer hub.Close()
	slow, _ := hub.Subscribe(t.Context(), "a")
	fast, _ := hub.Subscribe(t.Context(), "a")
	other, _ := hub.Subscribe(t.Context(), "b")

	for i := range cap(slow) + 10 {
		event := Click{OwnerID: "a", Code: "abc", At: time.Unix(int64(i), 0)}
		hub.Publish(event)
		select {
		case got := <-fast:
			if got != event {
				t.Fatalf("event %d = %+v", i, got)
			}
		default:
			t.Fatal("fast subscriber missed an event")
		}
	}
	if len(slow) != subscriberQueueSize || len(other) != 0 {
		t.Fatalf("slow queue = %d, other owner = %d", len(slow), len(other))
	}
}

func TestHubSubscriptionLifetime(t *testing.T) {
	hub := NewHub()
	ctx, cancel := context.WithCancel(t.Context())
	ch, unsubscribe := hub.Subscribe(ctx, "a")
	other, remove := hub.Subscribe(t.Context(), "a")
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("stream is still open")
		}
	case <-time.After(time.Second):
		t.Fatal("canceled subscription not released")
	}
	unsubscribe()
	hub.Publish(Click{OwnerID: "a", Code: "abc"})
	if len(other) != 1 {
		t.Fatal("canceling a subscription affected another one")
	}
	remove()
	remove()
	if len(hub.owners) != 0 {
		t.Fatal("retained empty owner")
	}
	canceled, _ := hub.Subscribe(ctx, "a")
	empty, _ := hub.Subscribe(t.Context(), "")
	active, _ := hub.Subscribe(t.Context(), "a")
	hub.Close()
	hub.Close()
	late, _ := hub.Subscribe(t.Context(), "a")
	for _, stream := range []<-chan Click{canceled, empty, active, late} {
		select {
		case _, ok := <-stream:
			if ok {
				t.Fatal("unexpected click")
			}
		default:
			t.Fatal("expected a closed stream")
		}
	}
}

func TestHubConcurrentCloseAndPublish(t *testing.T) {
	hub := NewHub()
	var wg sync.WaitGroup
	for range 20 {
		ctx, cancel := context.WithCancel(t.Context())
		_, unsubscribe := hub.Subscribe(ctx, "a")
		wg.Go(func() {
			defer cancel()
			for range 50 {
				hub.Publish(Click{OwnerID: "a", Code: "abc"})
			}
		})
		wg.Go(unsubscribe)
	}
	wg.Go(hub.Close)
	wg.Wait()
}
