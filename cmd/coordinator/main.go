// Command coordinator is the stateless reservation service (docs/api.md).
//
// Phase 0: loads and validates the config, logs startup, and exits. With
// -serve it instead serves GET /health until interrupted.
package main

import (
	"context"
	"errors"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nikhilsk98/SkyGrid/internal/cli"
	"github.com/nikhilsk98/SkyGrid/internal/grid"
)

const binary = "coordinator"

// shutdownTimeout bounds how long in-flight requests may take after a signal.
const shutdownTimeout = 5 * time.Second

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
	serveHTTP := fs.Bool("serve", false, "serve HTTP on coordinator.listen_addr until interrupted")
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
	log.Info("starting",
		slog.String("config", *configPath),
		slog.Bool("serve", *serveHTTP),
		slog.Any("coordinator", cfg.Coordinator),
		slog.Any("grid", cfg.Grid),
		slog.Int("regions", g.RegionCount()),
		slog.Any("metadata", cfg.Metadata),
		slog.Any("shards", cfg.Shards),
	)
	if !*serveHTTP {
		log.Info("phase 0: -serve not set, exiting")
		return 0
	}

	ln, err := new(net.ListenConfig).Listen(ctx, "tcp", cfg.Coordinator.ListenAddr)
	if err != nil {
		log.Error("listen failed", slog.String("addr", cfg.Coordinator.ListenAddr), slog.Any("error", err))
		return 1
	}
	if err := serve(ctx, log, ln); err != nil {
		log.Error("server failed", slog.Any("error", err))
		return 1
	}
	log.Info("stopped")
	return 0
}

// serve runs the HTTP server on ln until ctx is canceled, then shuts it down
// gracefully.
func serve(ctx context.Context, log *slog.Logger, ln net.Listener) error {
	srv := &http.Server{
		Handler:           newMux(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	log.Info("listening", slog.String("addr", ln.Addr().String()))

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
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

func newMux() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", handleHealth)
	return mux
}

// handleHealth reports liveness. docs/api.md says /health should also check
// the metadata DB; that arrives with the DB wiring in Phase 1.
func handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `{"status":"ok"}`+"\n")
}
