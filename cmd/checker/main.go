// Command checker verifies the safety invariants in docs/design.md section 6.
//
// Phase 0: loads and validates the config, logs startup, and exits.
package main

import (
	"errors"
	"flag"
	"io"
	"log/slog"
	"os"

	"github.com/nikhilsk98/SkyGrid/internal/cli"
)

const binary = "checker"

func main() {
	os.Exit(run(os.Args[1:], os.Stderr))
}

func run(args []string, logOut io.Writer) int {
	log := cli.NewLogger(logOut, binary)
	fs := flag.NewFlagSet(binary, flag.ContinueOnError)
	configPath := cli.ConfigFlag(fs)
	cfg, err := cli.Load(fs, args, configPath)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	log.Info("starting",
		slog.String("config", *configPath),
		slog.Any("metadata", cfg.Metadata),
		slog.Any("shards", cfg.Shards),
	)
	log.Info("phase 0: no work implemented yet, exiting")
	return 0
}
