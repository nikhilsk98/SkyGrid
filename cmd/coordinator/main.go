// Command coordinator is the stateless reservation service (docs/api.md).
//
// By default it serves POST /reserve, GET /health and GET /metrics on
// coordinator.listen_addr until SIGINT or SIGTERM. With -check-config it
// only loads and validates the config, prints it with passwords redacted,
// and exits.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/cli"
	"github.com/nikhilsk98/SkyGrid/internal/config"
	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/httpapi"
	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/metrics"
	"github.com/nikhilsk98/SkyGrid/internal/reserve"
	"github.com/nikhilsk98/SkyGrid/internal/router"
	"github.com/nikhilsk98/SkyGrid/internal/store"
	"github.com/nikhilsk98/SkyGrid/internal/txnid"
)

const binary = "coordinator"

// shutdownTimeout bounds how long in-flight requests may drain after a signal.
const shutdownTimeout = 10 * time.Second

// startupTimeout bounds connecting to the databases at startup.
const startupTimeout = 15 * time.Second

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
	checkConfig := fs.Bool("check-config", false, "load and validate the config, print it (passwords redacted), and exit")
	cfg, err := cli.Load(fs, args, configPath)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	g, err := grid.FromConfig(cfg.Grid)
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	if *checkConfig {
		if err := printRedacted(stdout, cfg); err != nil {
			log.Error("print config", slog.Any("error", err))
			return 1
		}
		return 0
	}

	log.Info("starting",
		slog.String("config", *configPath),
		slog.Any("coordinator", cfg.Coordinator),
		slog.Any("grid", cfg.Grid),
		slog.Int("regions", g.RegionCount()),
		slog.Any("metadata", cfg.Metadata),
		slog.Any("shards", cfg.Shards),
	)

	handler, closeAll, err := wire(ctx, cfg, g, log)
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	defer closeAll()

	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.Coordinator.ListenAddr)
	if err != nil {
		log.Error("listen failed", slog.String("addr", cfg.Coordinator.ListenAddr), slog.Any("error", err))
		return 1
	}
	if err := serve(ctx, log, ln, handler, cfg.Coordinator.RequestTimeout()); err != nil {
		log.Error("server failed", slog.Any("error", err))
		return 1
	}
	log.Info("stopped")
	return 0
}

// wire builds config -> grid -> txnid generator -> store -> router ->
// metadata -> service -> HTTP handler. closeAll closes every pool.
func wire(ctx context.Context, cfg *config.Config, g *grid.Grid, log *slog.Logger) (http.Handler, func(), error) {
	cfg.Coordinator.ID = resolveID(cfg.Coordinator.ID, os.Hostname, txnid.MaxCoordinatorIDLen)
	log.Info("coordinator id", slog.String("id", cfg.Coordinator.ID))
	ids, err := txnid.NewGenerator(cfg.Coordinator.ID, nil)
	if err != nil {
		return nil, nil, err
	}

	startCtx, cancel := context.WithTimeout(ctx, startupTimeout)
	defer cancel()
	shards, err := store.NewPostgres(startCtx, cfg, log)
	if err != nil {
		return nil, nil, err
	}
	meta, err := metadata.New(startCtx, cfg.Metadata.DSN, cfg.Coordinator.PoolSizePerShard)
	if err != nil {
		shards.Close()
		return nil, nil, err
	}

	shardIDs := make([]int, 0, len(cfg.Shards))
	for _, sh := range cfg.Shards {
		shardIDs = append(shardIDs, sh.ID)
	}
	rt, err := router.NewTableRouter(startCtx, meta, g.RegionCount(), shardIDs, log)
	if err != nil {
		shards.Close()
		meta.Close()
		return nil, nil, err
	}
	go rt.Run(ctx, cfg.Coordinator.RoutingRefresh())
	version, placement := rt.Version()
	log.Info("routing table loaded", slog.Int64("version", version), slog.String("placement", placement))

	hooks, err := crashHooks(os.Getenv, rand.Float64, os.Exit, log) // #nosec G404 -- fault injection only
	if err != nil {
		shards.Close()
		meta.Close()
		return nil, nil, err
	}

	m := metrics.New()
	co := cfg.Coordinator
	svc, err := reserve.New(reserve.Deps{
		Metrics:       m,
		Hooks:         hooks,
		Grid:          g,
		Router:        rt,
		Store:         shards,
		Flights:       meta,
		IDs:           ids,
		Clock:         time.Now,
		RandN:         rand.Int64N, // #nosec G404 -- backoff jitter does not need crypto randomness
		Log:           log,
		Decisions:     meta,
		CoordinatorID: cfg.Coordinator.ID,
		Settings: reserve.Settings{
			MaxAttempts:             co.MaxAttempts,
			LockTimeout:             co.LockTimeout(),
			BackoffBase:             co.BackoffBase(),
			BackoffMax:              co.BackoffMax(),
			RequestTimeout:          co.RequestTimeout(),
			SlotDuration:            cfg.Grid.SlotDuration(),
			MaxFutureSlots:          int64(co.MaxFutureSlots),
			ClockSkewToleranceSlots: int64(co.ClockSkewToleranceSlots),
		},
	})
	if err != nil {
		shards.Close()
		meta.Close()
		return nil, nil, err
	}
	closeAll := func() {
		shards.Close()
		meta.Close()
	}
	h := httpapi.NewHandler(svc, meta, log)
	h.Handle("/metrics", m.Handler())
	return h, closeAll, nil
}

// serve runs the HTTP server on ln until ctx is canceled, then stops
// accepting new connections and lets in-flight requests finish for up to
// shutdownTimeout.
func serve(ctx context.Context, log *slog.Logger, ln net.Listener, handler http.Handler, requestTimeout time.Duration) error {
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		// A response may take the whole request timeout, plus some slack.
		WriteTimeout: requestTimeout + 5*time.Second,
		IdleTimeout:  60 * time.Second,
		// Requests do not inherit the signal context, so a shutdown drains
		// them instead of canceling them midway.
		BaseContext: func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("listening", slog.String("addr", ln.Addr().String()))

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Info("shutting down", slog.Duration("drain", shutdownTimeout))
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// printRedacted writes cfg as indented JSON with every DSN password hidden.
func printRedacted(w io.Writer, cfg *config.Config) error {
	c := *cfg
	c.Metadata.DSN = config.RedactDSN(c.Metadata.DSN)
	c.Shards = make(config.ShardList, len(cfg.Shards))
	for i, sh := range cfg.Shards {
		c.Shards[i] = config.Shard{ID: sh.ID, DSN: config.RedactDSN(sh.DSN)}
	}
	out, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(out))
	return err
}
