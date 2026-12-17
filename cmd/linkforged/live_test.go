package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/al-bo/rd-linkforge/internal/click"
)

type failedClickStore struct{ click.NoopStore }

func (failedClickStore) Append(context.Context, []click.Click) error {
	return errors.New("store unavailable")
}

func TestOnlyStoredClicksCountAndPublish(t *testing.T) {
	for _, tc := range []struct {
		name  string
		store click.Store
		want  int
	}{
		{"saved", click.NoopStore{}, 1},
		{"failed", failedClickStore{}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := click.NewHub()
			defer hub.Close()
			counters := click.NewCounters()
			defer counters.Close()
			events, unsubscribe := hub.Subscribe(t.Context(), "user")
			defer unsubscribe()

			pipeline := click.NewPipeline(tc.store, click.WithWorkers(1), click.WithSink(storedClicks{counters, hub}))
			pipeline.Start()
			at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			event := click.Click{OwnerID: "user", Code: "abc", At: at}
			if !pipeline.Submit(event) {
				t.Fatal("click not accepted")
			}
			if err := pipeline.Shutdown(t.Context()); err != nil {
				t.Fatal(err)
			}
			buckets, err := counters.Series(t.Context(), "abc", click.Window{From: at, To: at.Add(time.Hour)}, click.GranularityHour)
			if err != nil || len(buckets) != tc.want || len(events) != tc.want {
				t.Fatalf("buckets = %v, events = %d, error = %v", buckets, len(events), err)
			}
			if tc.want == 1 && (<-events != event || buckets[0].Clicks != 1) {
				t.Fatal("stored click differs from its live event or counter")
			}
		})
	}
}
