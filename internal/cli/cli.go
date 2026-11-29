// Package cli holds the startup steps every SkyGrid binary shares: the
// -config flag, config loading, and the JSON logger.
package cli

import (
	"flag"
	"fmt"
	"io"
	"log/slog"

	"github.com/nikhilsk98/SkyGrid/internal/config"
)

// NewLogger returns a JSON logger that tags every record with the binary name.
func NewLogger(w io.Writer, binary string) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, nil)).With(slog.String("binary", binary))
}

// ConfigFlag registers the standard -config flag on fs.
func ConfigFlag(fs *flag.FlagSet) *string {
	return fs.String("config", config.DefaultPath, "path to the SkyGrid YAML config")
}

// Load parses args into fs (which must already have ConfigFlag registered
// through configPath) and loads the config it names. It returns flag.ErrHelp
// unchanged when -h is passed.
func Load(fs *flag.FlagSet, args []string, configPath *string) (*config.Config, error) {
	if err := fs.Parse(args); err != nil {
		return nil, err
	}
	if fs.NArg() > 0 {
		return nil, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}
	return config.Load(*configPath)
}
