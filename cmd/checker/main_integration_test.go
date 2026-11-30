package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nikhilsk98/SkyGrid/internal/checker"
	"github.com/nikhilsk98/SkyGrid/internal/testdb"
)

// skipUnlessIntegration skips unless SKYGRID_INTEGRATION=1.
func skipUnlessIntegration(t *testing.T) { t.Helper(); testdb.SkipUnlessIntegration(t) }

const insertRow = `INSERT INTO reservations (cell_id, time_slot, region_id, drone_id, txn_id) VALUES ($1, $2, $3, $4, $5)`

func TestIntegrationCheckerDetectsPlantedViolations(t *testing.T) {
	skipUnlessIntegration(t)
	env := testdb.NewEnv(t)
	ctx := context.Background()

	// 1. The same (cell, slot) on shard 0 and shard 1.
	testdb.Exec(t, env.Shards[0], insertRow, 5, 1000, 0, 1, "dup-a")
	testdb.Exec(t, env.Shards[1], insertRow, 5, 1000, 0, 2, "dup-b")

	// 2. A wrong region_id: cell 99 = (99, 0) is region 4, not 3.
	testdb.Exec(t, env.Shards[2], insertRow, 99, 1000, 3, 3, "bad-region")

	// 3. A flight from (0,0) to (3,0) at slot 2000 that is missing its last step (cell 3).
	for i := range 3 {
		testdb.Exec(t, env.Shards[0], insertRow, i, 2000+i, 0, 4, "partial")
	}
	testdb.Exec(t, env.Meta, `INSERT INTO flights (txn_id, drone_id, from_cell, to_cell, start_slot, end_slot, cross_shard)
		VALUES ('partial', 4, 0, 3, 2000, 2003, false)`)

	// 4. A leftover prepared transaction. Its GID is cluster-wide, so make it
	// unique to this test, and roll it back before the database is dropped.
	gid := fmt.Sprintf("skygrid:planted-%d", time.Now().UnixNano())
	conn, err := pgx.Connect(ctx, env.Config.Shards[3].DSN)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		"BEGIN",
		`INSERT INTO reservations (cell_id, time_slot, region_id, drone_id, txn_id) VALUES (50, 1, 2, 9, 'planted')`,
		"PREPARE TRANSACTION '" + gid + "'",
	} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	_ = conn.Close(ctx)
	t.Cleanup(func() { testdb.Exec(t, env.Shards[3], "ROLLBACK PREPARED '"+gid+"'") })

	for k, v := range env.EnvOverrides() {
		t.Setenv(k, v)
	}
	var stdout bytes.Buffer
	code := run(ctx, []string{"-config", "../../config/skygrid.yaml", "-json"}, &stdout, io.Discard)
	if code != checker.ExitViolations {
		t.Fatalf("exit code %d, want %d\n%s", code, checker.ExitViolations, stdout.String())
	}
	var report checker.Report
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("decode report: %v\n%s", err, stdout.String())
	}
	got := map[string]int{}
	for _, f := range report.Violations {
		got[f.Kind] = f.Count
	}
	for _, kind := range []string{checker.KindDoubleBooking, checker.KindWrongRegion, checker.KindFlightMismatch, checker.KindPreparedLeft} {
		if got[kind] < 1 {
			t.Errorf("%s not reported: %v", kind, got)
		}
	}
	if report.Counts.Shards != 4 || report.Counts.Flights != 1 {
		t.Errorf("counts %+v", report.Counts)
	}
}

func TestIntegrationCheckerCleanDatabases(t *testing.T) {
	skipUnlessIntegration(t)
	env := testdb.NewEnv(t)
	for k, v := range env.EnvOverrides() {
		t.Setenv(k, v)
	}
	var stdout bytes.Buffer
	if code := run(context.Background(), []string{"-config", "../../config/skygrid.yaml"}, &stdout, io.Discard); code != checker.ExitClean {
		t.Fatalf("exit code %d on empty databases\n%s", code, stdout.String())
	}
}
