package metrics

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestMetricNamesAndLabels(t *testing.T) {
	m := New()
	m.Request("reserved", true, 12*time.Millisecond)
	m.TwoPC("commit")
	m.Retry("lock_timeout")
	m.RecoveryAction("rollback")
	m.ShardTxn(2, "2pc")

	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body, _ := io.ReadAll(rec.Body)
	out := string(body)
	for _, want := range []string{
		`skygrid_reserve_requests_total{result="reserved"} 1`,
		`skygrid_reserve_requests_total{result="conflict"} 0`,
		`skygrid_reserve_latency_seconds_bucket{cross_shard="true",le="0.015"} 1`,
		`skygrid_2pc_total{outcome="commit"} 1`,
		`skygrid_2pc_total{outcome="abort"} 0`,
		`skygrid_retries_total{reason="lock_timeout"} 1`,
		`skygrid_recovery_actions_total{action="rollback"} 1`,
		`skygrid_shard_txns_total{kind="2pc",shard="2"} 1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %s", want)
		}
	}
}

func TestNilIsSafe(t *testing.T) {
	var m *Metrics
	m.Request("reserved", false, time.Millisecond)
	m.TwoPC("abort")
	m.Retry("shard_error")
	m.RecoveryAction("commit")
	m.ShardTxn(0, "single")
}
