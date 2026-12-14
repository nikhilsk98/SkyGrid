// Command recovery resolves stale skygrid:* prepared transactions using the
// decision log (docs/design.md section 4).
//
// Every recovery.scan_interval_ms it lists prepared transactions older than
// recovery.prepared_age_threshold_ms on every shard, claims ABORT in
// decision_log unless a decision exists, and applies the stored decision.
// With -once it scans a single time and exits (used by experiment runners
// before the safety checker). A shard that is down is skipped and retried on
// the next scan.
package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/cli"
	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/recovery"
	"github.com/nikhilsk98/SkyGrid/internal/store"
)

const binary = "recovery"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stderr)
	stop()
	os.Exit(code)
}

func run(ctx context.Context, args []string, logOut io.Writer) int {
	log := cli.NewLogger(logOut, binary)
	fs := flag.NewFlagSet(binary, flag.ContinueOnError)
	configPath := cli.ConfigFlag(fs)
	once := fs.Bool("once", false, "scan once and exit (exit 1 if anything could not be resolved)")
	minAge := fs.Duration("min-age", -1, "only resolve prepared transactions older than this (default recovery.prepared_age_threshold_ms)")
	cfg, err := cli.Load(fs, args, configPath)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	age := cfg.Recovery.PreparedAgeThreshold()
	if *minAge >= 0 {
		age = *minAge
	}
	log.Info("starting",
		slog.String("config", *configPath),
		slog.Any("recovery", cfg.Recovery),
		slog.Duration("min_age", age),
		slog.Bool("once", *once),
		slog.Any("metadata", cfg.Metadata),
		slog.Any("shards", cfg.Shards),
	)

	startCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	shards, err := store.NewPostgres(startCtx, cfg, log)
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	defer shards.Close()
	meta, err := metadata.New(startCtx, cfg.Metadata.DSN, 4)
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	defer meta.Close()

	res := &recovery.Resolver{Store: shards, Decisions: meta, MinAge: age, Log: log}
	report := func(st recovery.Stats) {
		if st.Found > 0 || st.Errors > 0 || len(st.ShardsDown) > 0 {
			log.Info("scan", slog.Int("found", st.Found), slog.Int("committed", st.Committed),
				slog.Int("rolled_back", st.RolledBack), slog.Int("errors", st.Errors), slog.Any("shards_down", st.ShardsDown))
		}
	}
	if *once {
		st := res.ScanOnce(ctx)
		report(st)
		log.Info("scan done", slog.Int("found", st.Found), slog.Int("committed", st.Committed), slog.Int("rolled_back", st.RolledBack))
		if st.Errors > 0 || len(st.ShardsDown) > 0 {
			return 1
		}
		return 0
	}
	res.Run(ctx, cfg.Recovery.ScanInterval(), report)
	log.Info("stopped")
	return 0
}
