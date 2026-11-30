// Package testdb gives integration tests throwaway databases.
//
// Integration tests run only when SKYGRID_INTEGRATION=1 and the local Docker
// databases are up (make up). They never touch the dev "skygrid" databases:
// every test gets fresh databases named skygrid_t_<random> on the same
// Postgres containers, with the repository migrations applied, and drops them
// when it finishes.
//
// Only _test.go files should import this package.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nikhilsk98/SkyGrid/internal/config"
	"github.com/nikhilsk98/SkyGrid/internal/db"
)

// EnvVar enables integration tests when set to "1".
const EnvVar = "SKYGRID_INTEGRATION"

// SkipUnlessIntegration skips t unless SKYGRID_INTEGRATION=1.
func SkipUnlessIntegration(t *testing.T) {
	t.Helper()
	if os.Getenv(EnvVar) != "1" {
		t.Skipf("integration test: set %s=1 and run `make up` to enable", EnvVar)
	}
}

// Env is a full set of throwaway databases: one metadata DB and one DB per
// configured shard.
type Env struct {
	// Config is the repository config with every DSN pointing at the
	// throwaway databases.
	Config *config.Config
	Meta   *pgxpool.Pool
	Shards map[int]*pgxpool.Pool
}

// NewEnv creates throwaway databases for the metadata DB and every shard,
// applies the migrations, and registers cleanup that drops them.
func NewEnv(t *testing.T) *Env {
	t.Helper()
	SkipUnlessIntegration(t)
	root := RepoRoot(t)
	cfg, err := config.Load(filepath.Join(root, config.DefaultPath))
	if err != nil {
		t.Fatalf("testdb: load config: %v", err)
	}

	env := &Env{Config: cfg, Shards: map[int]*pgxpool.Pool{}}
	cfg.Metadata.DSN = NewDatabase(t, cfg.Metadata.DSN, filepath.Join(root, "migrations", "metadata"))
	env.Meta = Pool(t, cfg.Metadata.DSN)
	for i, sh := range cfg.Shards {
		cfg.Shards[i].DSN = NewDatabase(t, sh.DSN, filepath.Join(root, "migrations", "shard"))
		env.Shards[sh.ID] = Pool(t, cfg.Shards[i].DSN)
	}
	return env
}

// EnvOverrides returns SKYGRID_* variables that point a binary at env's
// databases, for tests that run a command's run() function.
func (e *Env) EnvOverrides() map[string]string {
	m := map[string]string{"SKYGRID_METADATA_DSN": e.Config.Metadata.DSN}
	for _, sh := range e.Config.Shards {
		m[config.ShardEnvKey(sh.ID)] = sh.DSN
	}
	return m
}

// RepoRoot returns the directory holding go.mod.
func RepoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("testdb: go.mod not found")
		}
		dir = parent
	}
}

// NewDatabase creates skygrid_t_<random> on the server that devDSN points
// to, applies every .sql file in migrationsDir (in name order), and returns
// the new database's DSN. The database is dropped in t.Cleanup.
func NewDatabase(t *testing.T, devDSN, migrationsDir string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	name := "skygrid_t_" + randomHex(t, 6)
	adminDSN := withDatabase(t, devDSN, "postgres")
	admin, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		t.Fatalf("testdb: connect to %s: %v (is `make up` running?)", config.RedactDSN(adminDSN), err)
	}
	defer admin.Close(context.Background())
	// The name is generated above from hex digits only, so it is safe to splice in.
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatalf("testdb: create %s: %v", name, err)
	}
	t.Cleanup(func() { dropDatabase(t, adminDSN, name) })

	dsn := withDatabase(t, devDSN, name)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("testdb: connect to %s: %v", name, err)
	}
	defer conn.Close(context.Background())

	files, err := filepath.Glob(filepath.Join(migrationsDir, "*.sql"))
	if err != nil || len(files) == 0 {
		t.Fatalf("testdb: no migrations in %s (%v)", migrationsDir, err)
	}
	sort.Strings(files)
	for _, f := range files {
		sql, err := os.ReadFile(f) // #nosec G304 -- repository migration files
		if err != nil {
			t.Fatal(err)
		}
		// Exec without arguments uses the simple protocol, which accepts
		// several statements in one string.
		if _, err := conn.Exec(ctx, string(sql)); err != nil {
			t.Fatalf("testdb: apply %s to %s: %v", filepath.Base(f), name, err)
		}
	}
	return dsn
}

// Pool opens a pool on dsn, closed in t.Cleanup.
func Pool(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	p, err := db.NewPool(ctx, dsn, 10)
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	t.Cleanup(p.Close)
	return p
}

func dropDatabase(t *testing.T, adminDSN, name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		t.Errorf("testdb: drop %s: %v", name, err)
		return
	}
	defer admin.Close(context.Background())
	// FORCE terminates connections the test may have left open.
	if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
		t.Errorf("testdb: drop %s: %v", name, err)
	}
}

// withDatabase returns dsn (a postgres:// URL) with its database replaced.
func withDatabase(t *testing.T, dsn, database string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatalf("testdb: DSN must be a postgres:// URL, got %q", config.RedactDSN(dsn))
	}
	u.Path = "/" + database
	return u.String()
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return strings.ToLower(hex.EncodeToString(b))
}

// Exec runs sql on pool and fails the test on error.
func Exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if _, err := pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("testdb: %s: %v", sql, err)
	}
}

// Count returns the result of a SELECT count(*) query.
func Count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatalf("testdb: %s: %v", sql, err)
	}
	return n
}
