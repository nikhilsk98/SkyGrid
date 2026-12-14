package router

import (
	"context"
	"testing"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/placement"
	"github.com/nikhilsk98/SkyGrid/internal/testdb"
)

func TestIntegrationTableRouterFollowsSeed(t *testing.T) {
	env := testdb.NewEnv(t)
	ctx := context.Background()
	meta, err := metadata.New(ctx, env.Config.Metadata.DSN, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer meta.Close()

	tr, err := NewTableRouter(ctx, meta, 20, []int{0, 1, 2, 3}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if v, p := tr.Version(); v != 1 || p != placement.Scattered {
		t.Fatalf("seeded version %d %s", v, p)
	}
	if s, _ := tr.ShardFor(ctx, 6); s != 2 {
		t.Fatalf("scattered: region 6 on %d, want 2", s)
	}

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go tr.Run(runCtx, 20*time.Millisecond)

	m, _ := placement.NeighborMap(20, 4)
	if _, err := meta.WriteRouting(ctx, m, placement.Neighbor); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		if v, _ := tr.Version(); v == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("router did not pick up version 2")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if s, _ := tr.ShardFor(ctx, 6); s != 1 {
		t.Fatalf("neighbor: region 6 on %d, want 1", s)
	}
}
