//go:build integration

// Package pgtest supports PostgreSQL integration tests.
package pgtest

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Config reads a database URL from the named environment variable without logging it.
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

// Context bounds database work to 15 seconds or the end of the test.
func Context(t testing.TB) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// OpenPool verifies connectivity and closes the pool at test cleanup.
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

// RequireDenied checks that PostgreSQL refused the operation for lack of privilege.
func RequireDenied(t testing.TB, err error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("expected insufficient_privilege, got %T", err)
	}
}
