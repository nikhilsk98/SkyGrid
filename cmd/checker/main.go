// Command checker verifies the safety invariants in docs/design.md section 6
// against the metadata DB and every configured shard.
//
// Exit codes: 0 no violations, 1 violations found, 2 the check could not run
// (bad config, unreachable database, failed query).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nikhilsk98/SkyGrid/internal/checker"
	"github.com/nikhilsk98/SkyGrid/internal/cli"
	"github.com/nikhilsk98/SkyGrid/internal/config"
	"github.com/nikhilsk98/SkyGrid/internal/db"
	"github.com/nikhilsk98/SkyGrid/internal/grid"
)

const binary = "checker"

// connectTimeout bounds connecting to each database.
const connectTimeout = 10 * time.Second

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
	asJSON := fs.Bool("json", false, "print a machine-readable JSON report")
	maxExamples := fs.Int("max-examples", checker.DefaultMaxExamples, "examples printed per violation type (counts are always complete)")
	cfg, err := cli.Load(fs, args, configPath)
	if errors.Is(err, flag.ErrHelp) {
		return checker.ExitClean
	}
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return checker.ExitError
	}
	g, err := grid.FromConfig(cfg.Grid)
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return checker.ExitError
	}

	meta, shards, err := connect(ctx, cfg)
	if err != nil {
		log.Error("cannot run check", slog.Any("error", err))
		return checker.ExitError
	}
	defer func() {
		meta.Close()
		for _, p := range shards {
			p.Close()
		}
	}()

	report, err := checker.Check(ctx, g, meta, shards, *maxExamples)
	if err != nil {
		log.Error("cannot run check", slog.Any("error", err))
		return checker.ExitError
	}

	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			log.Error("write report", slog.Any("error", err))
			return checker.ExitError
		}
	} else if err := checker.WriteHuman(stdout, report); err != nil {
		log.Error("write report", slog.Any("error", err))
		return checker.ExitError
	}
	return report.ExitCode()
}

// connect opens a small pool on the metadata DB and on every shard. Any
// unreachable database is an error: a check that skips a shard proves nothing.
func connect(ctx context.Context, cfg *config.Config) (*pgxpool.Pool, map[int]*pgxpool.Pool, error) {
	open := func(name, dsn string) (*pgxpool.Pool, error) {
		cctx, cancel := context.WithTimeout(ctx, connectTimeout)
		defer cancel()
		p, err := db.NewPool(cctx, dsn, 2)
		if err != nil {
			return nil, fmt.Errorf("%s unreachable: %w", name, err)
		}
		return p, nil
	}
	meta, err := open("metadata", cfg.Metadata.DSN)
	if err != nil {
		return nil, nil, err
	}
	shards := make(map[int]*pgxpool.Pool, len(cfg.Shards))
	for _, sh := range cfg.Shards {
		p, err := open(fmt.Sprintf("shard %d", sh.ID), sh.DSN)
		if err != nil {
			meta.Close()
			for _, q := range shards {
				q.Close()
			}
			return nil, nil, err
		}
		shards[sh.ID] = p
	}
	return meta, shards, nil
}
