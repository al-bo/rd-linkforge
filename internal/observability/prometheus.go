package observability

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Prometheus owns one registry per daemon, independent of the process-wide registry.
type Prometheus struct {
	registry    *prometheus.Registry
	requests    *prometheus.CounterVec
	duration    *prometheus.HistogramVec
	cacheHits   prometheus.Counter
	cacheMisses prometheus.Counter
	dropped     prometheus.Counter
	queueDepth  prometheus.Gauge
	connections prometheus.Gauge
	wsDropped   prometheus.Counter
}

var _ Metrics = (*Prometheus)(nil)

func NewPrometheus() *Prometheus {
	labels := []string{"route", "status"}
	m := &Prometheus{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "http_requests_total", Help: "HTTP requests by route template and response status.",
		}, labels),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "http_request_duration_seconds", Help: "HTTP handler duration, including only the handshake for WebSocket upgrades.",
			Buckets: []float64{0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5},
		}, labels),
		cacheHits: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cache_hits_total", Help: "Link lookups served from the shared cache.",
		}),
		cacheMisses: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "cache_misses_total", Help: "Link lookups missing from the shared cache.",
		}),
		dropped: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "clicks_dropped_total", Help: "Clicks rejected by the pipeline or lost on a storage error.",
		}),
		queueDepth: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "click_queue_depth", Help: "Clicks waiting in the queue, excluding batches already taken by workers.",
		}),
		connections: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "ws_connections", Help: "Active authenticated live click subscriptions.",
		}),
		wsDropped: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "ws_messages_dropped_total", Help: "Live deliveries skipped because a subscriber queue was full.",
		}),
	}
	m.registry.MustRegister(m.requests, m.duration, m.cacheHits, m.cacheMisses,
		m.dropped, m.queueDepth, m.connections, m.wsDropped)
	return m
}

// Handler exposes only this daemon's metrics.
func (m *Prometheus) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

func (m *Prometheus) ObserveRequest(route string, status int, d time.Duration) {
	code := strconv.Itoa(status)
	m.requests.WithLabelValues(route, code).Inc()
	m.duration.WithLabelValues(route, code).Observe(d.Seconds())
}

func (m *Prometheus) ObserveCacheLookup(hit bool) {
	if hit {
		m.cacheHits.Inc()
	} else {
		m.cacheMisses.Inc()
	}
}

func (m *Prometheus) ObserveClickDropped()     { m.dropped.Inc() }
func (m *Prometheus) SetQueueDepth(n int)      { m.queueDepth.Set(float64(n)) }
func (m *Prometheus) AddWSConnections(n int)   { m.connections.Add(float64(n)) }
func (m *Prometheus) ObserveWSMessageDropped() { m.wsDropped.Inc() }
