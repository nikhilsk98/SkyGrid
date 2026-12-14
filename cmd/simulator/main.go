// Command simulator generates open-loop /reserve load against the
// coordinator and writes per-request results.
//
// Defaults come from the simulator section of the config; flags override
// them. Output goes to results/<run>/requests.csv and summary.json.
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
	"path/filepath"
	"syscall"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/cli"
	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/sim"
)

const binary = "simulator"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// options are the effective settings of one run, written into summary.json.
type options struct {
	URL              string  `json:"url"`
	Drones           int     `json:"drones"`
	Rate             float64 `json:"rate"`
	DurationSec      float64 `json:"duration_sec"`
	CrossRegionRatio float64 `json:"cross_region_ratio"`
	HotSpot          bool    `json:"hot_spot"`
	Seed             uint64  `json:"seed"`
	LeadSlots        int64   `json:"lead_slots"`
	Workers          int     `json:"workers"`
	Out              string  `json:"out"`
	SlotDurationMS   int     `json:"slot_duration_ms"`
	RequestTimeoutMS int     `json:"client_timeout_ms"`
	CrossShardRatio  float64 `json:"cross_shard_ratio"`
	Placement        string  `json:"placement,omitempty"`
	RoutingVersion   int64   `json:"routing_version,omitempty"`
	ShardsUsed       int     `json:"shards_used,omitempty"`
	Fallbacks        int     `json:"cross_shard_fallbacks"`
}

func run(ctx context.Context, args []string, stdout, logOut io.Writer) int {
	log := cli.NewLogger(logOut, binary)
	fs := flag.NewFlagSet(binary, flag.ContinueOnError)
	configPath := cli.ConfigFlag(fs)
	// Zero defaults mean "use the config value" (see fs.Visit below).
	drones := fs.Int("drones", 0, "number of drones; drone_id is uniform in [1, drones] (default simulator.drones)")
	rate := fs.Float64("rate", 0, "offered requests per second (default simulator.request_rate_per_sec)")
	duration := fs.Duration("duration", 0, "how long to offer load, e.g. 30s (default simulator.duration_sec)")
	ratio := fs.Float64("cross-region-ratio", 0, "fraction of requests whose destination is in another region (default simulator.cross_region_ratio)")
	hotSpot := fs.Bool("hot-spot", false, "send 80% of destinations to region 12 (default simulator.hot_spot)")
	seed := fs.Uint64("seed", 1, "random seed; the same seed gives the same request sequence")
	out := fs.String("out", "", "output directory (default results/YYYYMMDD-HHMMSS-<uniform|hotspot>)")
	leadSlots := fs.Int64("lead-slots", 5, "start_slot = current slot + lead-slots")
	workers := fs.Int("workers", 256, "maximum requests in flight; ticks with no free worker are dropped")
	url := fs.String("url", "", "coordinator base URL (default simulator.coordinator_url)")
	crossShard := fs.Float64("cross-shard-ratio", -1, "if >= 0: fraction of requests whose path crosses shards under the current routing table (overrides -cross-region-ratio); the rest stay inside one region")

	cfg, err := cli.Load(fs, args, configPath)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}

	// Flags the user did not set fall back to the config file.
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	sc := cfg.Simulator
	if !set["drones"] {
		*drones = sc.Drones
	}
	if !set["rate"] {
		*rate = sc.RequestRatePerSec
	}
	if !set["duration"] {
		*duration = sc.Duration()
	}
	if !set["cross-region-ratio"] {
		*ratio = sc.CrossRegionRatio
	}
	if !set["hot-spot"] {
		*hotSpot = sc.HotSpot
	}
	if !set["url"] {
		*url = sc.CoordinatorURL
	}
	if *rate <= 0 || *duration <= 0 || *workers < 1 || *drones < 1 {
		log.Error("startup failed", slog.String("error", "rate, duration, workers and drones must be positive"))
		return 1
	}

	kind := "uniform"
	if *hotSpot {
		kind = "hotspot"
	}
	runName := time.Now().Format("20060102-150405") + "-" + kind
	if *out == "" {
		*out = filepath.Join("results", runName)
	} else {
		runName = filepath.Base(*out)
	}

	g, err := grid.FromConfig(cfg.Grid)
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	wc := sim.WorkloadConfig{Drones: *drones, CrossRegionRatio: *ratio, HotSpot: *hotSpot, Seed: *seed, CrossShardRatio: *crossShard}
	var routing metadata.Routing
	if *crossShard >= 0 {
		routing, wc.ShardOfRegion, err = loadRouting(ctx, cfg.Metadata.DSN, g.RegionCount())
		if err != nil {
			log.Error("startup failed", slog.Any("error", err))
			return 1
		}
	}
	w, err := sim.NewWorkload(g, wc)
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	if err := os.MkdirAll(*out, 0o750); err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}

	// The client must wait longer than the coordinator's own request timeout,
	// so a slow answer is recorded as what the coordinator said, not as a
	// client-side timeout.
	clientTimeout := cfg.Coordinator.RequestTimeout() + 5*time.Second
	opts := options{
		URL: *url, Drones: *drones, Rate: *rate, DurationSec: duration.Seconds(), CrossRegionRatio: *ratio,
		HotSpot: *hotSpot, Seed: *seed, LeadSlots: *leadSlots, Workers: *workers, Out: *out,
		SlotDurationMS: cfg.Grid.SlotDurationMS, RequestTimeoutMS: int(clientTimeout.Milliseconds()),
		CrossShardRatio: *crossShard, Placement: routing.Placement, RoutingVersion: routing.Version,
		ShardsUsed: countShards(wc.ShardOfRegion),
	}
	log.Info("starting", slog.Any("options", opts))

	sender := sim.NewHTTPSender(*url, *workers, clientTimeout)
	started := time.Now()
	records := sim.Run(ctx, sim.RunConfig{
		Rate: *rate, Duration: *duration, Workers: *workers,
		LeadSlots: *leadSlots, SlotDuration: cfg.Grid.SlotDuration(),
	}, w, sender)
	elapsed := time.Since(started)
	opts.Fallbacks = w.Fallbacks

	summary := sim.Summarize(runName, opts, started, elapsed, *rate, records)
	if err := writeOutputs(*out, records, summary); err != nil {
		log.Error("write results", slog.Any("error", err))
		return 1
	}
	_, _ = fmt.Fprint(stdout, sim.HumanSummary(summary))
	_, _ = fmt.Fprintf(stdout, "  results in %s\n", *out)
	return 0
}

func writeOutputs(dir string, records []sim.Record, summary sim.Summary) error {
	f, err := os.Create(filepath.Join(dir, "requests.csv")) // #nosec G304 G703 -- operator-chosen output dir
	if err != nil {
		return err
	}
	if err := sim.WriteCSV(f, records); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(summary, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "summary.json"), append(data, '\n'), 0o600) // #nosec G703 -- operator-chosen output dir
}

// loadRouting reads the routing table once for cross-shard mode.
func loadRouting(ctx context.Context, dsn string, regions int) (metadata.Routing, []int, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	meta, err := metadata.New(ctx, dsn, 1)
	if err != nil {
		return metadata.Routing{}, nil, err
	}
	defer meta.Close()
	r, err := meta.LoadRouting(ctx)
	if err != nil {
		return metadata.Routing{}, nil, err
	}
	shardOf := make([]int, regions)
	if len(r.Regions) != regions {
		return metadata.Routing{}, nil, fmt.Errorf("routing table has %d regions, grid has %d", len(r.Regions), regions)
	}
	for _, rr := range r.Regions {
		if rr.RegionID < 0 || rr.RegionID >= regions || rr.ShardID < 0 || rr.ShardID >= 64 {
			return metadata.Routing{}, nil, fmt.Errorf("bad routing row %+v", rr)
		}
		shardOf[rr.RegionID] = rr.ShardID
	}
	return r, shardOf, nil
}

// countShards counts distinct shards in a region map.
func countShards(shardOf []int) int {
	seen := map[int]bool{}
	for _, s := range shardOf {
		seen[s] = true
	}
	return len(seen)
}
