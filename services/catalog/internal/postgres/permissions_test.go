//go:build integration

package postgres_test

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

func dbConfig(t *testing.T, name string) *pgxpool.Config {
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

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func openPool(t *testing.T, ctx context.Context, config *pgxpool.Config) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		t.Fatal("cannot create catalog pool")
	}
	t.Cleanup(pool.Close)
	if err := pool.Ping(ctx); err != nil {
		t.Fatal("cannot connect to catalog database")
	}
	return pool
}

func requireDenied(t *testing.T, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("expected insufficient_privilege, got %T", err)
	}
}

func TestApplicationPermissions(t *testing.T) {
	ctx := testContext(t)
	config := dbConfig(t, "CATALOG_DATABASE_URL")
	pool := openPool(t, ctx, config)
	var role string
	var excess bool
	err := pool.QueryRow(ctx, `SELECT current_user, has_table_privilege(current_user, 'public.products', 'INSERT,UPDATE,DELETE,TRUNCATE')`).Scan(&role, &excess)
	if err != nil || role != "catalog_app" || excess {
		t.Fatalf("unexpected catalog application privileges (role=%q excess=%t)", role, excess)
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal("cannot begin DDL permission check")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, `CREATE TABLE public.permission_probe (n integer)`)
	requireDenied(t, err)

	// Keep this role's credentials, changing only the destination database.
	foreign := config.ConnConfig.Copy()
	foreign.Database = dbConfig(t, "ORDERS_DATABASE_URL").ConnConfig.Database
	conn, err := pgx.ConnectConfig(ctx, foreign)
	if err == nil {
		_ = conn.Close(ctx)
		t.Fatal("application role connected to peer database")
	}
	requireDenied(t, err)
}
