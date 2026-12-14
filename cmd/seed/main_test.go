package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/nikhilsk98/SkyGrid/internal/testdb"
)

func TestRunRejectsBadFlags(t *testing.T) {
	for _, args := range [][]string{
		{"-shards", "9"},
		{"-shards", "-1"},
		{"-placement", "diagonal"},
	} {
		var out, log bytes.Buffer
		args = append([]string{"-config", "../../config/skygrid.yaml"}, args...)
		if code := run(context.Background(), args, &out, &log); code != 1 {
			t.Errorf("%v: exit %d, want 1", args, code)
		}
	}
}

func TestIntegrationSeedRewritesRouting(t *testing.T) {
	env := testdb.NewEnv(t)
	for k, v := range env.EnvOverrides() {
		t.Setenv(k, v)
	}
	var out, log bytes.Buffer
	args := []string{"-config", "../../config/skygrid.yaml", "-shards", "2", "-placement", "neighbor"}
	if code := run(context.Background(), args, &out, &log); code != 0 {
		t.Fatalf("exit %d\n%s", code, log.String())
	}
	if !strings.Contains(out.String(), "routing_version 2: neighbor placement on 2 shard(s)") {
		t.Errorf("output:\n%s", out.String())
	}
	if n := testdb.Count(t, env.Meta, `SELECT count(*) FROM routing_table WHERE shard_id = (region_id / 10)`); n != 20 {
		t.Errorf("%d of 20 regions placed as neighbor halves", n)
	}

	// With a reservation present, seed refuses unless -force.
	testdb.Exec(t, env.Shards[1], `INSERT INTO reservations (cell_id, time_slot, region_id, drone_id, txn_id) VALUES (1, 1, 0, 1, 'x')`)
	args = []string{"-config", "../../config/skygrid.yaml", "-shards", "4"}
	if code := run(context.Background(), args, &out, &log); code != 1 {
		t.Errorf("seed over data: exit %d, want 1", code)
	}
	if code := run(context.Background(), append(args, "-force"), &out, &log); code != 0 {
		t.Errorf("seed -force: exit %d\n%s", code, log.String())
	}
	if n := testdb.Count(t, env.Meta, `SELECT version FROM routing_version`); n != 3 {
		t.Errorf("version %d, want 3", n)
	}
}
