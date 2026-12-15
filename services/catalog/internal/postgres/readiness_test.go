//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"

	"example.com/shop/internal/platform/pgtest"
	"example.com/shop/services/catalog/internal/postgres"
)

func TestReadyOnReadOnlyCatalog(t *testing.T) {
	ctx := pgtest.Context(t)
	config := pgtest.Config(t, "CATALOG_DATABASE_URL")
	config.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	r := postgres.New(pgtest.OpenPool(t, ctx, config))

	if err := r.Ready(ctx); err != nil {
		t.Fatalf("read-only catalog readiness returned %T", err)
	}

	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if err := r.Ready(stopped); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled readiness returned %T, want context.Canceled", err)
	}
	if err := r.Ready(ctx); err != nil {
		t.Fatalf("readiness after cancellation returned %T", err)
	}
}
