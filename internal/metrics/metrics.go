// internal/metrics/metrics.go
package metrics

import "github.com/prometheus/client_golang/prometheus"

// Metrics holds all the prometheus collectors for the gateway.
// One instance is created at startup and shared across the pipeline.
type Metrics struct {
	RequestsTotal    *prometheus.CounterVec
	RequestDuration  *prometheus.HistogramVec
	UpstreamErrors   *prometheus.CounterVec
	CircuitBreaker   *prometheus.GaugeVec
	ActiveRoutes     prometheus.Gauge
}

func New(reg prometheus.Registerer) *Metrics {
	m := &Metrics{
		// Total requests — labels let you slice by service, method, status
		RequestsTotal: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "gateway_requests_total",
				Help: "Total number of requests proxied by the gateway",
			},
			[]string{"service", "method", "status"},
		),

		// Latency histogram — buckets in milliseconds
		// Chosen to give good resolution at p50, p95, p99
		RequestDuration: prometheus.NewHistogramVec(
			prometheus.HistogramOpts{
				Name:    "gateway_request_duration_ms",
				Help:    "Request duration in milliseconds",
				Buckets: []float64{5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000},
			},
			[]string{"service", "method"},
		),

		// Upstream errors by service — helps identify which service is struggling
		UpstreamErrors: prometheus.NewCounterVec(
			prometheus.CounterOpts{
				Name: "gateway_upstream_errors_total",
				Help: "Total upstream errors per service",
			},
			[]string{"service", "reason"}, // reason: "timeout", "connection_refused", "5xx"
		),

		// Circuit breaker state per service — useful for alerting
		// 0 = closed (healthy), 1 = open (dead), 2 = half-open (recovering)
		CircuitBreaker: prometheus.NewGaugeVec(
			prometheus.GaugeOpts{
				Name: "gateway_circuit_breaker_state",
				Help: "Circuit breaker state per service (0=closed, 1=open, 2=half-open)",
			},
			[]string{"service"},
		),

		// Total active routes in memory — drops to 0 if registry reload fails
		ActiveRoutes: prometheus.NewGauge(
			prometheus.GaugeOpts{
				Name: "gateway_active_routes",
				Help: "Number of active routes currently in the route table",
			},
		),
	}

	// Register all collectors
	reg.MustRegister(
		m.RequestsTotal,
		m.RequestDuration,
		m.UpstreamErrors,
		m.CircuitBreaker,
		m.ActiveRoutes,
	)

	return m
}