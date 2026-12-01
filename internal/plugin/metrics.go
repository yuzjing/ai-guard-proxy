package plugin

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	InflightRequests = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "ai_guard_inflight_requests",
			Help: "Current number of active inference/streaming requests per bucket.",
		},
		[]string{"bucket"},
	)

	QueuedRequests = promauto.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "ai_guard_queued_requests",
			Help: "Current number of requests waiting in queue per bucket.",
		},
		[]string{"bucket"},
	)

	RequestsTotal = promauto.NewCounterVec(
		prometheus.CounterOpts{
			Name: "ai_guard_requests_total",
			Help: "Total number of requests processed or rejected by bucket and status.",
		},
		[]string{"bucket", "status"},
	)

	QueueWaitSeconds = promauto.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "ai_guard_queue_wait_seconds",
			Help:    "Histogram of time spent waiting for a concurrency slot.",
			Buckets: []float64{0.05, 0.2, 0.5, 1, 3, 5, 10, 15, 30},
		},
		[]string{"bucket"},
	)
)
