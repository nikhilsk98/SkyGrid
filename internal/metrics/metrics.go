// Package metrics defines the Prometheus metrics from docs/design.md
// section 7. Every method is safe on a nil receiver, so components can run
// without metrics in tests.
package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Metrics holds every SkyGrid metric on its own registry.
type Metrics struct {
	reg       *prometheus.Registry
	requests  *prometheus.CounterVec
	latency   *prometheus.HistogramVec
	twoPC     *prometheus.CounterVec
	retries   *prometheus.CounterVec
	recovery  *prometheus.CounterVec
	shardTxns *prometheus.CounterVec
}

// latencyBuckets cover 1 ms .. 5 s (the request timeout).
var latencyBuckets = []float64{.001, .002, .004, .006, .008, .01, .015, .02, .03, .05, .075, .1, .15, .2, .3, .5, .75, 1, 2, 5}

// New creates and registers every metric, plus Go runtime and process
// collectors.
func New() *Metrics {
	m := &Metrics{
		reg: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "skygrid_reserve_requests_total", Help: "POST /reserve answers by result.",
		}, []string{"result"}),
		latency: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name: "skygrid_reserve_latency_seconds", Help: "POST /reserve latency, all attempts included.", Buckets: latencyBuckets,
		}, []string{"cross_shard"}),
		twoPC: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "skygrid_2pc_total", Help: "Two-phase commit attempts by outcome.",
		}, []string{"outcome"}),
		retries: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "skygrid_retries_total", Help: "Retried attempts by reason.",
		}, []string{"reason"}),
		recovery: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "skygrid_recovery_actions_total", Help: "Prepared transactions resolved by recovery, per shard.",
		}, []string{"action"}),
		shardTxns: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "skygrid_shard_txns_total", Help: "Committed reservations per shard (single-shard or 2PC participant).",
		}, []string{"shard", "kind"}),
	}
	m.reg.MustRegister(m.requests, m.latency, m.twoPC, m.retries, m.recovery, m.shardTxns,
		collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
	// Pre-create the fixed label values so dashboards show zeros, not gaps.
	for _, r := range []string{"reserved", "conflict", "unavailable", "invalid"} {
		m.requests.WithLabelValues(r)
	}
	for _, o := range []string{"commit", "abort"} {
		m.twoPC.WithLabelValues(o)
	}
	for _, r := range []string{"lock_timeout", "unique_violation", "shard_error"} {
		m.retries.WithLabelValues(r)
	}
	for _, a := range []string{"commit", "rollback"} {
		m.recovery.WithLabelValues(a)
	}
	return m
}

// Handler serves the registry in Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.reg, promhttp.HandlerOpts{Registry: m.reg})
}

// Request records one /reserve answer.
func (m *Metrics) Request(result string, crossShard bool, d time.Duration) {
	if m == nil {
		return
	}
	m.requests.WithLabelValues(result).Inc()
	m.latency.WithLabelValues(strconv.FormatBool(crossShard)).Observe(d.Seconds())
}

// TwoPC records a finished 2PC attempt: "commit" or "abort".
func (m *Metrics) TwoPC(outcome string) {
	if m != nil {
		m.twoPC.WithLabelValues(outcome).Inc()
	}
}

// Retry records one retried attempt.
func (m *Metrics) Retry(reason string) {
	if m != nil {
		m.retries.WithLabelValues(reason).Inc()
	}
}

// RecoveryAction records "commit" or "rollback" by the recovery service.
func (m *Metrics) RecoveryAction(action string) {
	if m != nil {
		m.recovery.WithLabelValues(action).Inc()
	}
}

// ShardTxn records a committed reservation on a shard; kind is "single" or
// "2pc".
func (m *Metrics) ShardTxn(shard int, kind string) {
	if m != nil {
		m.shardTxns.WithLabelValues(strconv.Itoa(shard), kind).Inc()
	}
}
