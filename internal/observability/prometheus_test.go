package observability

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPrometheusSamplesAndRegistryIsolation(t *testing.T) {
	m := NewPrometheus()
	m.ObserveRequest("/{code}", http.StatusFound, 4*time.Millisecond)
	m.ObserveRequest("/{code}", http.StatusFound, 6*time.Millisecond)
	m.ObserveCacheLookup(true)
	m.ObserveCacheLookup(false)
	m.ObserveClickDropped()
	m.SetQueueDepth(5)
	m.SetQueueDepth(2)
	m.AddWSConnections(2)
	m.AddWSConnections(-1)
	m.ObserveWSMessageDropped()

	scrape := func(metrics *Prometheus) string {
		t.Helper()
		w := httptest.NewRecorder()
		metrics.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
		if w.Code != http.StatusOK {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	body := scrape(m)
	for _, sample := range []string{
		`http_requests_total{route="/{code}",status="302"} 2`,
		`http_request_duration_seconds_bucket{route="/{code}",status="302",le="0.005"} 1`,
		`http_request_duration_seconds_count{route="/{code}",status="302"} 2`,
		"cache_hits_total 1", "cache_misses_total 1", "clicks_dropped_total 1",
		"click_queue_depth 2", "ws_connections 1", "ws_messages_dropped_total 1",
	} {
		if !strings.Contains(body, "\n"+sample+"\n") {
			t.Errorf("missing sample %s", sample)
		}
	}
	if next := scrape(NewPrometheus()); !strings.Contains(next, "\ncache_hits_total 0\n") || strings.Contains(next, "/{code}") {
		t.Error("registries unexpectedly shared metrics")
	}
}
