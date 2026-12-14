// Command ops runs the database chores an experiment needs between
// repetitions: apply migrations, empty the databases, write the routing table
// and run the consistency checker. It works as a one-shot CLI
//
//	ops migrate | ops reset | ops seed -shards 4 -placement neighbor | ops check
//
// or as a small HTTP service (ops serve) so a remote load-test runner can drive
// the chores without starting a new container for each one. The service has no
// authentication: deploy it only behind a firewall that admits the operator.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nikhilsk98/SkyGrid/internal/checker"
	"github.com/nikhilsk98/SkyGrid/internal/cli"
	"github.com/nikhilsk98/SkyGrid/internal/config"
	"github.com/nikhilsk98/SkyGrid/internal/db"
	"github.com/nikhilsk98/SkyGrid/internal/grid"
	"github.com/nikhilsk98/SkyGrid/internal/metadata"
	"github.com/nikhilsk98/SkyGrid/internal/placement"
	"github.com/nikhilsk98/SkyGrid/migrations"
)

const binary = "ops"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

func usage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "usage: ops [-config path] migrate|reset|seed [-shards N -placement P]|check|serve [-addr :9102]")
}

func run(ctx context.Context, args []string, stdout, logOut io.Writer) int {
	log := cli.NewLogger(logOut, binary)
	fset := flag.NewFlagSet(binary, flag.ContinueOnError)
	configPath := cli.ConfigFlag(fset)
	if err := fset.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Error("startup failed", slog.Any("error", err))
		return 1
	}
	rest := fset.Args()
	if len(rest) == 0 {
		usage(logOut)
		return 2
	}
	o := &ops{cfg: cfg}
	cmd, cargs := rest[0], rest[1:]
	var out any
	switch cmd {
	case "migrate":
		out, err = o.migrate(ctx)
	case "reset":
		out, err = o.reset(ctx)
	case "seed":
		sf := flag.NewFlagSet("seed", flag.ContinueOnError)
		n := sf.Int("shards", len(cfg.Shards), "shards to use")
		p := sf.String("placement", placement.Scattered, "scattered or neighbor")
		if err := sf.Parse(cargs); err != nil {
			return 2
		}
		out, err = o.seed(ctx, *n, *p)
	case "check":
		var rep *checker.Report
		rep, err = o.check(ctx)
		if err == nil {
			_ = writeJSON(stdout, rep)
			return rep.ExitCode()
		}
	case "serve":
		sf := flag.NewFlagSet("serve", flag.ContinueOnError)
		addr := sf.String("addr", ":9102", "listen address")
		if err := sf.Parse(cargs); err != nil {
			return 2
		}
		err = o.serve(ctx, *addr, log)
	default:
		usage(logOut)
		return 2
	}
	if err != nil {
		log.Error(cmd+" failed", slog.Any("error", err))
		return 1
	}
	if out != nil {
		_ = writeJSON(stdout, out)
	}
	return 0
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

type ops struct {
	cfg *config.Config
	mu  sync.Mutex // one chore at a time
}

func (o *ops) open(ctx context.Context) (*pgxpool.Pool, map[int]*pgxpool.Pool, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	meta, err := db.NewPool(cctx, o.cfg.Metadata.DSN, 2)
	if err != nil {
		return nil, nil, fmt.Errorf("metadata unreachable: %w", err)
	}
	shards := map[int]*pgxpool.Pool{}
	for _, sh := range o.cfg.Shards {
		p, err := db.NewPool(cctx, sh.DSN, 2)
		if err != nil {
			closeAll(meta, shards)
			return nil, nil, fmt.Errorf("shard %d unreachable: %w", sh.ID, err)
		}
		shards[sh.ID] = p
	}
	return meta, shards, nil
}

func closeAll(meta *pgxpool.Pool, shards map[int]*pgxpool.Pool) {
	if meta != nil {
		meta.Close()
	}
	for _, p := range shards {
		p.Close()
	}
}

func applyDir(ctx context.Context, p *pgxpool.Pool, fsys fs.FS, dir string) ([]string, error) {
	names, err := fs.Glob(fsys, dir+"/*.sql")
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	for _, n := range names {
		sql, err := fs.ReadFile(fsys, n)
		if err != nil {
			return nil, err
		}
		if _, err := p.Exec(ctx, string(sql)); err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
	}
	return names, nil
}

func (o *ops) migrate(ctx context.Context) (map[string]any, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	meta, shards, err := o.open(ctx)
	if err != nil {
		return nil, err
	}
	defer closeAll(meta, shards)
	applied, err := applyDir(ctx, meta, migrations.Metadata, "metadata")
	if err != nil {
		return nil, fmt.Errorf("metadata: %w", err)
	}
	for id, p := range shards {
		if _, err := applyDir(ctx, p, migrations.Shard, "shard"); err != nil {
			return nil, fmt.Errorf("shard %d: %w", id, err)
		}
	}
	return map[string]any{"metadata_files": applied, "shards": len(shards)}, nil
}

// reset rolls back leftover SkyGrid prepared transactions and empties
// reservations, flights and the decision log. The routing table is kept.
func (o *ops) reset(ctx context.Context) (map[string]any, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	meta, shards, err := o.open(ctx)
	if err != nil {
		return nil, err
	}
	defer closeAll(meta, shards)
	rolled := 0
	for id, p := range shards {
		rows, err := p.Query(ctx, `SELECT gid FROM pg_prepared_xacts WHERE gid LIKE 'skygrid:%' AND database = current_database()`)
		if err != nil {
			return nil, fmt.Errorf("shard %d: %w", id, err)
		}
		var gids []string
		for rows.Next() {
			var g string
			if err := rows.Scan(&g); err != nil {
				rows.Close()
				return nil, err
			}
			gids = append(gids, g)
		}
		rows.Close()
		for _, g := range gids {
			// gid comes from pg_prepared_xacts and matched the skygrid: prefix.
			if _, err := p.Exec(ctx, "ROLLBACK PREPARED '"+g+"'"); err != nil {
				return nil, fmt.Errorf("shard %d rollback %s: %w", id, g, err)
			}
			rolled++
		}
		if _, err := p.Exec(ctx, `TRUNCATE reservations`); err != nil {
			return nil, fmt.Errorf("shard %d: %w", id, err)
		}
	}
	if _, err := meta.Exec(ctx, `TRUNCATE flights, decision_log`); err != nil {
		return nil, fmt.Errorf("metadata: %w", err)
	}
	return map[string]any{"rolled_back_prepared": rolled, "shards": len(shards)}, nil
}

func (o *ops) seed(ctx context.Context, n int, strategy string) (map[string]any, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if n < 1 || n > len(o.cfg.Shards) {
		return nil, fmt.Errorf("shards must be in 1..%d", len(o.cfg.Shards))
	}
	g, err := grid.FromConfig(o.cfg.Grid)
	if err != nil {
		return nil, err
	}
	m, err := placement.Map(strategy, g.RegionCount(), n)
	if err != nil {
		return nil, err
	}
	mc, err := metadata.New(ctx, o.cfg.Metadata.DSN, 2)
	if err != nil {
		return nil, err
	}
	defer mc.Close()
	v, err := mc.WriteRouting(ctx, m, strategy)
	if err != nil {
		return nil, err
	}
	cols, rows := o.cfg.Grid.RegionCols, o.cfg.Grid.RegionRows
	return map[string]any{
		"routing_version":            v,
		"placement":                  strategy,
		"shards":                     n,
		"cross_shard_neighbor_pairs": placement.CrossShardNeighbors(m, cols, rows),
	}, nil
}

func (o *ops) check(ctx context.Context) (*checker.Report, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	g, err := grid.FromConfig(o.cfg.Grid)
	if err != nil {
		return nil, err
	}
	meta, shards, err := o.open(ctx)
	if err != nil {
		return nil, err
	}
	defer closeAll(meta, shards)
	return checker.Check(ctx, g, meta, shards, checker.DefaultMaxExamples)
}

func (o *ops) serve(ctx context.Context, addr string, log *slog.Logger) error {
	mux := http.NewServeMux()
	reply := func(w http.ResponseWriter, v any, err error) {
		w.Header().Set("Content-Type", "application/json")
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			_ = writeJSON(w, map[string]string{"error": err.Error()})
			return
		}
		_ = writeJSON(w, v)
	}
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]string{"status": "ok"}, nil)
	})
	mux.HandleFunc("POST /migrate", func(w http.ResponseWriter, r *http.Request) {
		v, err := o.migrate(r.Context())
		reply(w, v, err)
	})
	mux.HandleFunc("POST /reset", func(w http.ResponseWriter, r *http.Request) {
		v, err := o.reset(r.Context())
		reply(w, v, err)
	})
	mux.HandleFunc("POST /seed", func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.Atoi(r.URL.Query().Get("shards"))
		if err != nil {
			n = len(o.cfg.Shards)
		}
		p := r.URL.Query().Get("placement")
		if p == "" {
			p = placement.Scattered
		}
		v, err := o.seed(r.Context(), n, p)
		reply(w, v, err)
	})
	mux.HandleFunc("GET /check", func(w http.ResponseWriter, r *http.Request) {
		v, err := o.check(r.Context())
		reply(w, v, err)
	})
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	log.Info("ops listening", slog.String("addr", addr))
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
