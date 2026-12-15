package click

import "testing"

func TestQueueDepthReturnsToZero(t *testing.T) {
	m := &hw5Metrics{}
	p := NewPipeline(newHW5Store(), WithWorkers(3), WithQueueSize(2), WithMetrics(m))
	if !p.Submit(hw5Click("a")) || !p.Submit(hw5Click("b")) || p.Submit(hw5Click("c")) {
		t.Fatal("the queue should hold two clicks")
	}
	p.Start()
	hw5Shutdown(t, p)
	if len(m.depths) == 0 || m.depths[len(m.depths)-1] != 0 || m.dropped.Load() != 1 {
		t.Fatalf("depths=%v dropped=%d", m.depths, m.dropped.Load())
	}
}

type hubMetricsSpy struct {
	active  int
	dropped int
}

func (m *hubMetricsSpy) AddWSConnections(delta int) { m.active += delta }
func (m *hubMetricsSpy) ObserveWSMessageDropped()   { m.dropped++ }

func TestHubCountsDropsPerSubscriberAndClosesOnce(t *testing.T) {
	m := &hubMetricsSpy{}
	hub := NewHub(WithHubMetrics(m))
	slow, remove := hub.Subscribe(t.Context(), "owner")
	hub.Subscribe(t.Context(), "owner")
	hub.Subscribe(t.Context(), "other")
	hub.Subscribe(t.Context(), "")
	for range cap(slow) + 1 {
		hub.Publish(Click{OwnerID: "owner"})
	}
	if m.active != 3 || m.dropped != 2 {
		t.Fatalf("active=%d dropped=%d", m.active, m.dropped)
	}
	remove()
	remove()
	if m.active != 2 {
		t.Errorf("active after unsubscribe = %d", m.active)
	}
	hub.Close()
	hub.Close()
	if m.active != 0 {
		t.Errorf("active after close = %d", m.active)
	}
}
