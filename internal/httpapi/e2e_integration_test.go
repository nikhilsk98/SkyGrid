package httpapi

import (
	"context"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/reserve"
	"github.com/nikhilsk98/SkyGrid/internal/router"
	"github.com/nikhilsk98/SkyGrid/internal/store"
	"github.com/nikhilsk98/SkyGrid/internal/testdb"
	"github.com/nikhilsk98/SkyGrid/internal/txnid"
)

// skipUnlessIntegration skips unless SKYGRID_INTEGRATION=1.
func skipUnlessIntegration(t *testing.T) { t.Helper(); testdb.SkipUnlessIntegration(t) }

// TestIntegrationHTTPEndToEnd runs the real handler, service, store and
// metadata client against throwaway databases.
func TestIntegrationHTTPEndToEnd(t *testing.T) {
	skipUnlessIntegration(t)
	env := testdb.NewEnv(t)
	cfg := env.Config
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()

	g, err := grid.FromConfig(cfg.Grid)
	if err != nil {
		t.Fatal(err)
	}
	st, err := store.NewPostgres(ctx, cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	meta, err := metadata.New(ctx, cfg.Metadata.DSN, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(meta.Close)
	ids, err := txnid.NewGenerator("e2e", nil)
	if err != nil {
		t.Fatal(err)
	}
	const maxAttempts = 3
	co := cfg.Coordinator
	svc, err := reserve.New(reserve.Deps{
		Grid: g, Router: router.SingleShardRouter{}, Store: st, Flights: meta, IDs: ids,
		Clock: time.Now, RandN: rand.Int64N, Log: log, Decisions: meta, CoordinatorID: "itest",
		Settings: reserve.Settings{
			MaxAttempts: maxAttempts, LockTimeout: co.LockTimeout(), BackoffBase: co.BackoffBase(),
			BackoffMax: co.BackoffMax(), RequestTimeout: co.RequestTimeout(), SlotDuration: cfg.Grid.SlotDuration(),
			MaxFutureSlots: int64(co.MaxFutureSlots), ClockSkewToleranceSlots: int64(co.ClockSkewToleranceSlots),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(NewHandler(svc, meta, log))
	t.Cleanup(srv.Close)

	now, _ := grid.SlotAt(time.Now(), cfg.Grid.SlotDuration())
	start := now + 30
	body := func(slot int64, toX int) string {
		return `{"drone_id":57,"from":{"x":3,"y":10},"to":{"x":` + itoa(toX) + `,"y":62},"start_slot":` + itoa64(slot) + `}`
	}

	// Health.
	if code, _, out := do(t, http.MethodGet, srv.URL+"/health", ""); code != http.StatusOK || out["status"] != "ok" {
		t.Fatalf("health: %d %v", code, out)
	}

	// 200: reserve the docs/api.md path at start, start+1 and start+2.
	for i := range int64(maxAttempts) {
		code, _, out := do(t, http.MethodPost, srv.URL+"/reserve", body(start+i, 80))
		if code != http.StatusOK || out["status"] != StatusReserved || out["path_length"] != 130.0 || out["start_slot"] != float64(start+i) {
			t.Fatalf("reserve at start+%d: %d %v", i, code, out)
		}
	}
	if n := testdb.Count(t, env.Meta, `SELECT count(*) FROM flights`); n != maxAttempts {
		t.Errorf("flights rows = %d, want %d", n, maxAttempts)
	}

	// 409: the same path at start is taken at start, start+1 and start+2,
	// so every attempt in the budget hits unique_violation.
	code, _, out := do(t, http.MethodPost, srv.URL+"/reserve", body(start, 80))
	if code != http.StatusConflict || out["status"] != StatusConflict || out["attempts"] != float64(maxAttempts) {
		t.Fatalf("409 case: %d %v", code, out)
	}
	if out["reason"] == "" || out["txn_id"] == "" {
		t.Errorf("409 body missing reason or txn_id: %v", out)
	}

	// 400: destination outside the grid.
	code, _, out = do(t, http.MethodPost, srv.URL+"/reserve", body(start, 100))
	if code != http.StatusBadRequest || out["reason"] != "to.x out of range" {
		t.Fatalf("400 case: %d %v", code, out)
	}
}

func itoa(v int) string     { return strconv.Itoa(v) }
func itoa64(v int64) string { return strconv.FormatInt(v, 10) }
