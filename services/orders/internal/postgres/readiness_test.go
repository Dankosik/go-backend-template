//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"example.com/shop/internal/platform/pgtest"
	"example.com/shop/services/orders/internal/orders"
	"example.com/shop/services/orders/internal/postgres"
)

func TestReadyFollowsSessionWriteMode(t *testing.T) {
	ctx := pgtest.Context(t)
	cfg := pgtest.Config(t, "ORDERS_DATABASE_URL")
	cfg.MaxConns = 1
	pool := pgtest.OpenPool(t, ctx, cfg)
	r := postgres.New(pool)

	if _, err := pool.Exec(ctx, "SET default_transaction_read_only = on"); err != nil {
		t.Fatal("cannot make session read-only")
	}
	key, input, item := fixture()
	_, err := r.InsertOrLoad(ctx, key, input, item)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "25006" {
		t.Fatalf("read-only INSERT returned %T, want SQLSTATE 25006", err)
	}
	if err := r.Ready(ctx); err == nil {
		t.Fatal("read-only session reported ready for writes")
	}

	if _, err := pool.Exec(ctx, "SET default_transaction_read_only = off"); err != nil {
		t.Fatal("cannot restore write mode")
	}
	before := pool.Stat().AcquireCount()
	if err := r.Ready(ctx); err != nil {
		t.Fatalf("writable session not ready: %T", err)
	}
	if n := pool.Stat().AcquireCount() - before; n != 1 {
		t.Fatalf("readiness acquired %d connections, want one", n)
	}
	if _, found, err := r.Find(ctx, orders.RequestKey{BuyerID: "probe", Key: "probe"}); err != nil || found {
		t.Fatal("expected readiness to leave the probe key unused")
	}

	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if err := r.Ready(stopped); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled readiness returned %T", err)
	}
}

// EXPLAIN accepts DEFERRABLE UNIQUE even though ON CONFLICT cannot use it.
// Check the migrated key itself alongside the real writes in the replay tests.
func TestDraftConflictArbiter(t *testing.T) {
	ctx := pgtest.Context(t)
	pool := pgtest.OpenPool(t, ctx, pgtest.Config(t, "ORDERS_DATABASE_URL"))
	var ok bool
	err := pool.QueryRow(ctx, `SELECT EXISTS (
		SELECT FROM pg_constraint c JOIN pg_index i ON i.indexrelid = c.conindid
		WHERE c.conrelid = 'public.drafts'::regclass
		  AND c.contype = 'u' AND NOT c.condeferrable
		  AND i.indisvalid AND i.indisready AND i.indimmediate
		  AND (SELECT array_agg(attname ORDER BY attname) FROM pg_attribute
		       WHERE attrelid = c.conrelid AND attnum = ANY(c.conkey))
		      = ARRAY['buyer_id', 'request_key']::name[]
	)`).Scan(&ok)
	if err != nil || !ok {
		t.Fatalf("missing valid NOT DEFERRABLE UNIQUE (buyer_id, request_key), error %T", err)
	}
}
