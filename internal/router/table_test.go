package router

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/metadata"
)

type fakeLoader struct {
	mu      sync.Mutex
	routing metadata.Routing
	err     error
}

func (f *fakeLoader) LoadRouting(context.Context) (metadata.Routing, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.routing, f.err
}

func (f *fakeLoader) RoutingVersion(context.Context) (int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.routing.Version, f.err
}

func (f *fakeLoader) set(r metadata.Routing, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.routing, f.err = r, err
}

func routing(version int64, shardOf func(int) int) metadata.Routing {
	r := metadata.Routing{Version: version, Placement: "test"}
	for region := range 20 {
		r.Regions = append(r.Regions, metadata.RegionRoute{RegionID: region, ShardID: shardOf(region), Status: metadata.StatusActive})
	}
	return r
}

var quiet = slog.New(slog.NewTextHandler(io.Discard, nil))

func TestTableRouterRoutesAndRefreshes(t *testing.T) {
	l := &fakeLoader{routing: routing(1, func(r int) int { return r % 4 })}
	tr, err := NewTableRouter(context.Background(), l, 20, []int{0, 1, 2, 3}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := tr.ShardFor(context.Background(), 7); s != 3 {
		t.Fatalf("region 7 on %d, want 3", s)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go tr.Run(ctx, 5*time.Millisecond)

	// A failing check keeps the cached table.
	l.set(routing(2, func(r int) int { return r / 5 }), errors.New("db down"))
	time.Sleep(30 * time.Millisecond)
	if s, _ := tr.ShardFor(context.Background(), 7); s != 3 {
		t.Fatalf("after failed refresh region 7 on %d, want 3", s)
	}

	l.set(routing(2, func(r int) int { return r / 5 }), nil)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if v, _ := tr.Version(); v == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("router did not reload version 2")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if s, _ := tr.ShardFor(context.Background(), 7); s != 1 {
		t.Fatalf("after reload region 7 on %d, want 1", s)
	}
}

func TestTableRouterRejectsBadTables(t *testing.T) {
	missing := routing(1, func(int) int { return 0 })
	missing.Regions = missing.Regions[:19]
	unknownShard := routing(1, func(int) int { return 9 })
	for name, r := range map[string]metadata.Routing{"missing region": missing, "unknown shard": unknownShard} {
		if _, err := NewTableRouter(context.Background(), &fakeLoader{routing: r}, 20, []int{0, 1}, quiet); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestTableRouterMigrating(t *testing.T) {
	r := routing(1, func(int) int { return 0 })
	r.Regions[4].Status = metadata.StatusMigrating
	tr, err := NewTableRouter(context.Background(), &fakeLoader{routing: r}, 20, []int{0}, quiet)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tr.ShardFor(context.Background(), 4)
	var me *MigratingError
	if !errors.As(err, &me) || me.Region != 4 || err.Error() != "region 4 is migrating" {
		t.Fatalf("got %v", err)
	}
	if _, err := tr.ShardFor(context.Background(), 20); !errors.Is(err, ErrUnknownRegion) {
		t.Fatalf("region 20: %v", err)
	}
}
