// Command seed rewrites routing_table for a shard count and placement
// strategy and bumps routing_version (docs/design.md section 8).
//
//	seed -shards 4 -placement scattered|neighbor [-force]
//
// Running coordinators pick up the new table within routing_refresh_ms.
// Changing placement is only safe on an empty system, so seed refuses to run
// while any shard holds reservations unless -force is given.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/cli"
	"github.com/nikhilsk98/SkyGrid/internal/config"
	"github.com/nikhilsk98/SkyGrid/internal/db"
	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/placement"
)

const binary = "seed"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, stdout, logOut io.Writer) int {
	log := cli.NewLogger(logOut, binary)
	fs := flag.NewFlagSet(binary, flag.ContinueOnError)
	configPath := cli.ConfigFlag(fs)
	shards := fs.Int("shards", 0, "number of shards to use, 1..len(config shards) (default: all configured shards)")
	strategy := fs.String("placement", placement.Scattered, "placement strategy: scattered or neighbor")
	force := fs.Bool("force", false, "rewrite the table even if shards hold reservations")
	cfg, err := cli.Load(fs, args, configPath)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	if *shards == 0 {
		*shards = len(cfg.Shards)
	}
	if *shards < 1 || *shards > len(cfg.Shards) {
		log.Error("startup failed", slog.String("error", fmt.Sprintf("-shards must be in 1..%d", len(cfg.Shards))))
		return 1
	}
	for i := range *shards {
		if _, ok := cfg.ShardDSN(i); !ok {
			log.Error("startup failed", slog.String("error", fmt.Sprintf("shard %d is not configured", i)))
			return 1
		}
	}
	g, err := grid.FromConfig(cfg.Grid)
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	m, err := placement.Map(*strategy, g.RegionCount(), *shards)
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}

	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if !*force {
		n, err := countReservations(ctx, cfg.Shards)
		if err != nil {
			log.Error("count reservations", slog.Any("error", err))
			return 1
		}
		if n > 0 {
			log.Error("refusing to change placement", slog.Int64("reservations", n), slog.String("hint", "make reset first, or pass -force"))
			return 1
		}
	}
	meta, err := metadata.New(ctx, cfg.Metadata.DSN, 2)
	if err != nil {
		log.Error("connect metadata", slog.Any("error", err))
		return 1
	}
	defer meta.Close()
	version, err := meta.WriteRouting(ctx, m, *strategy)
	if err != nil {
		log.Error("write routing", slog.Any("error", err))
		return 1
	}
	cols, rows := cfg.Grid.RegionCols, cfg.Grid.RegionRows
	_, _ = fmt.Fprintf(stdout, "routing_version %d: %s placement on %d shard(s)\n%s", version, *strategy, *shards, placement.Format(m, cols, rows))
	_, _ = fmt.Fprintf(stdout, "adjacent region pairs on different shards: %d\n", placement.CrossShardNeighbors(m, cols, rows))
	return 0
}

// countReservations sums reservations over every configured shard.
func countReservations(ctx context.Context, shards []configShard) (int64, error) {
	var total int64
	for _, sh := range shards {
		pool, err := db.NewPool(ctx, sh.DSN, 1)
		if err != nil {
			return 0, fmt.Errorf("shard %d: %w", sh.ID, err)
		}
		var n int64
		err = pool.QueryRow(ctx, `SELECT count(*) FROM reservations`).Scan(&n)
		pool.Close()
		if err != nil {
			return 0, fmt.Errorf("shard %d: %w", sh.ID, err)
		}
		total += n
	}
	return total, nil
}

// configShard is one configured shard.
type configShard = config.Shard
