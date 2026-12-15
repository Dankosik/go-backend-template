//go:build integration

package pgtest

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Config(t testing.TB, name string) *pgxpool.Config {
	t.Helper()
	url := os.Getenv(name)
	if url == "" {
		t.Fatalf("%s is required for integration tests", name)
	}
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatalf("cannot parse %s", name)
	}
	return config
}

func Context(t testing.TB) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func OpenPool(t testing.TB, ctx context.Context, config *pgxpool.Config) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal("cannot create PostgreSQL pool")
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatal("cannot connect to PostgreSQL")
	}
	return pool
}

func RequireCreateTableDenied(t testing.TB, ctx context.Context, pool *pgxpool.Pool) {
	t.Helper()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal("cannot begin DDL permission check")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `CREATE TABLE public.permission_probe (n integer)`)
	requireDenied(t, err)
}

func RequirePeerDatabaseDenied(t testing.TB, ctx context.Context, pool *pgxpool.Pool, peerURLEnv string) {
	t.Helper()
	foreign := pool.Config().ConnConfig
	foreign.Database = Config(t, peerURLEnv).ConnConfig.Database
	conn, err := pgx.ConnectConfig(ctx, foreign)
	if err == nil {
		_ = conn.Close(ctx)
		t.Fatal("application role connected to peer database")
	}
	requireDenied(t, err)
}

func requireDenied(t testing.TB, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("expected insufficient_privilege, got %T", err)
	}
}
