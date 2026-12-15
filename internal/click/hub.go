package click

import (
	"context"
	"sync"
)

const subscriberQueueSize = 64

// HubMetrics tracks authenticated subscriptions and individual missed deliveries.
type HubMetrics interface {
	AddWSConnections(delta int)
	ObserveWSMessageDropped()
}

type HubOption func(*Hub)

func WithHubMetrics(m HubMetrics) HubOption {
	return func(h *Hub) { h.metrics = m }
}

// Hub delivers stored clicks to subscribers of the same owner. It is safe for
// concurrent use. Create it with NewHub and call Close after the pipeline stops.
type Hub struct {
	mu      sync.RWMutex
	metrics HubMetrics
	// Each channel has a function to detach its context cancellation callback.
	owners map[string]map[chan Click]func() bool
}

var _ Publisher = (*Hub)(nil)

func NewHub(opts ...HubOption) *Hub {
	h := &Hub{owners: make(map[string]map[chan Click]func() bool)}
	for _, opt := range opts {
		opt(h)
	}
	return h
}

// Publish drops an event only for subscribers whose queues are full.
func (h *Hub) Publish(c Click) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for ch := range h.owners[c.OwnerID] {
		select {
		case ch <- c:
		default:
			if h.metrics != nil {
				h.metrics.ObserveWSMessageDropped()
			}
		}
	}
}

// Subscribe returns a bounded stream and an idempotent unsubscribe function.
// Canceling ctx also removes the subscription.
func (h *Hub) Subscribe(ctx context.Context, ownerID string) (<-chan Click, func()) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if ownerID == "" || ctx.Err() != nil || h.owners == nil {
		ch := make(chan Click)
		close(ch)

		return ch, func() {}
	}

	ch := make(chan Click, subscriberQueueSize)
	if h.owners[ownerID] == nil {
		h.owners[ownerID] = make(map[chan Click]func() bool)
	}

	unsubscribe := func() {
		h.mu.Lock()
		defer h.mu.Unlock()

		subs := h.owners[ownerID]
		if stop, ok := subs[ch]; ok {
			stop()
			delete(subs, ch)
			close(ch)
			if h.metrics != nil {
				h.metrics.AddWSConnections(-1)
			}
			if len(subs) == 0 {
				delete(h.owners, ownerID)
			}
		}
	}
	h.owners[ownerID][ch] = context.AfterFunc(ctx, unsubscribe)
	if h.metrics != nil {
		h.metrics.AddWSConnections(1)
	}
	return ch, unsubscribe
}

// Close ends all subscriptions and prevents new ones.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()

	for _, subs := range h.owners {
		if h.metrics != nil {
			h.metrics.AddWSConnections(-len(subs))
		}
		for ch, stop := range subs {
			stop()
			close(ch)
		}
	}
	h.owners = nil
}
