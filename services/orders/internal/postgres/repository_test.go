//go:build integration

package postgres_test

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"example.com/shop/internal/platform/pgtest"
	"example.com/shop/services/orders/internal/orders"
	"example.com/shop/services/orders/internal/postgres"
)

func fixture() (orders.RequestKey, orders.CreateInput, orders.ItemSnapshot) {
	return orders.RequestKey{BuyerID: "buyer", Key: rand.Text()},
		orders.CreateInput{ProductID: "p1", ExpectedPriceMinor: 1250, Currency: "RUB"},
		orders.ItemSnapshot{ProductID: "p1", Title: "Tea", UnitPriceMinor: 1250, Currency: "RUB"}
}

func TestConcurrentDuplicateAndReplay(t *testing.T) {
	ctx := pgtest.Context(t)
	pool := pgtest.OpenPool(t, ctx, pgtest.Config(t, "ORDERS_DATABASE_URL"))
	r := postgres.New(pool)
	key, input, item := fixture()
	if _, found, err := r.Find(ctx, key); found || err != nil {
		t.Fatal("fresh key did not yield a confirmed miss")
	}

	var results [8]orders.StoredDraft
	var inserted [len(results)]bool
	var errs [len(results)]error
	var workers sync.WaitGroup
	start := make(chan struct{})
	for n := range results {
		workers.Go(func() {
			<-start
			results[n], inserted[n], errs[n] = r.InsertOrLoad(ctx, key, input, item)
		})
	}
	close(start)
	workers.Wait()
	winner := results[0]
	if winner.Draft.ID == "" || winner.Draft.Status != "draft" || winner.Draft.Item != item || winner.Input != input {
		t.Fatalf("wrong winner: %+v", winner)
	}
	creations := 0
	for n := range results {
		if errs[n] != nil || results[n] != winner {
			t.Fatalf("contender %d: %+v, %T; want %+v", n, results[n], errs[n], winner)
		}
		if inserted[n] {
			creations++
		}
	}
	if creations != 1 {
		t.Fatalf("%d contenders reported insertion, want one", creations)
	}
	var count int
	err := pool.QueryRow(ctx, `SELECT count(*) FROM public.drafts WHERE buyer_id=$1 AND request_key=$2`, key.BuyerID, key.Key).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("duplicate submissions left %d records, error %T", count, err)
	}

	input.ProductID, item.ProductID, item.Title = "free", "free", "New title"
	input.ExpectedPriceMinor, item.UnitPriceMinor = 0, 0
	got, created, err := r.InsertOrLoad(ctx, key, input, item)
	if err != nil || created || got != winner {
		t.Fatalf("changed proposal returned %+v, %T; want original", got, err)
	}
	got, found, err := r.Find(ctx, key)
	if err != nil || !found || got != winner {
		t.Fatalf("persisted replay = %+v, %t, %T", got, found, err)
	}

	key.BuyerID = "other"
	got, created, err = r.InsertOrLoad(ctx, key, input, item)
	if err != nil || !created || got.Draft.ID == "" || got.Draft.ID == winner.Draft.ID || got.Input != input || got.Draft.Item != item {
		t.Fatalf("other buyer's draft = %+v, %T", got, err)
	}
}

func TestBlockedDuplicate(t *testing.T) {
	t.Run("winner commits", func(t *testing.T) { checkBlockedDuplicate(t, false) })
	t.Run("waiter canceled", func(t *testing.T) { checkBlockedDuplicate(t, true) })
}

func checkBlockedDuplicate(t *testing.T, cancelWaiter bool) {
	ctx := pgtest.Context(t)
	cfg := pgtest.Config(t, "ORDERS_DATABASE_URL")
	cfg.MaxConns = 1
	pool := pgtest.OpenPool(t, ctx, cfg)
	r := postgres.New(pool)
	var pid int32
	if err := pool.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&pid); err != nil {
		t.Fatal("cannot identify waiting session")
	}

	holder, err := pgtest.OpenPool(t, ctx, cfg.Copy()).Begin(ctx)
	if err != nil {
		t.Fatal("cannot start competing transaction")
	}
	defer func() { _ = holder.Rollback(ctx) }()
	key, input, item := fixture()
	var id string
	err = holder.QueryRow(ctx, `INSERT INTO public.drafts
		(buyer_id, request_key, product_id, title, unit_price_minor, currency)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id::text`,
		key.BuyerID, key.Key, item.ProductID, item.Title, item.UnitPriceMinor, item.Currency).Scan(&id)
	if err != nil {
		t.Fatalf("cannot hold draft key: %T", err)
	}

	waiter, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	t.Cleanup(func() { <-done })
	var got orders.StoredDraft
	var inserted bool
	var waitErr error
	go func() {
		proposal := item
		proposal.Title = "Different title"
		got, inserted, waitErr = r.InsertOrLoad(waiter, key, input, proposal)
		close(done)
	}()
	waitForBlock(t, ctx, holder, pid, done)

	if cancelWaiter {
		cancel()
	} else if err := holder.Commit(ctx); err != nil {
		t.Fatal("cannot commit winner")
	}
	select {
	case <-ctx.Done():
		t.Fatal("blocked INSERT did not return")
	case <-done:
	}

	if inserted {
		t.Fatal("blocked duplicate reported an insertion")
	}
	if cancelWaiter {
		if got != (orders.StoredDraft{}) || !errors.Is(waitErr, context.Canceled) || errors.Is(waitErr, orders.ErrOutcomeUnknown) {
			t.Fatalf("canceled insert = %+v, %T", got, waitErr)
		}
		if err := holder.Rollback(ctx); err != nil {
			t.Fatal("cannot release draft key")
		}
		if _, found, err := r.Find(ctx, key); found || err != nil {
			t.Fatal("single-slot pool did not confirm a miss after cancellation")
		}
		return
	}
	want := orders.StoredDraft{Input: input, Draft: orders.Draft{ID: id, Status: "draft", Item: item}}
	if waitErr != nil || got != want {
		t.Fatalf("blocked insert = %+v, %T; want committed winner %+v", got, waitErr, want)
	}
}

func waitForBlock(t *testing.T, ctx context.Context, holder pgx.Tx, pid int32, done <-chan struct{}) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for blocked INSERT")
		case <-done:
			t.Fatal("INSERT finished before the competing transaction released the key")
		case <-ticker.C:
			var blocked bool
			err := holder.QueryRow(ctx, "SELECT pg_backend_pid() = ANY(pg_blocking_pids($1))", pid).Scan(&blocked)
			if err != nil {
				t.Fatalf("cannot check blocking session: %T", err)
			}
			if blocked {
				return
			}
		}
	}
}

func TestFailureBeforeCommit(t *testing.T) {
	ctx := pgtest.Context(t)
	cfg := pgtest.Config(t, "ORDERS_DATABASE_URL")
	cfg.MaxConns = 1
	pool := pgtest.OpenPool(t, ctx, cfg)
	r := postgres.New(pool)
	if err := r.Ready(ctx); err != nil {
		t.Fatal("write plan unavailable on a migrated database")
	}
	var before, after int
	if err := pool.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&before); err != nil {
		t.Fatal("cannot read original connection identity")
	}
	key, input, item := fixture()
	item.Title = ""
	got, inserted, err := r.InsertOrLoad(ctx, key, input, item)
	if inserted || got != (orders.StoredDraft{}) || err == nil || errors.Is(err, orders.ErrOutcomeUnknown) {
		t.Fatalf("constraint rejection = %+v, %T", got, err)
	}
	if _, found, err := r.Find(ctx, key); err != nil || found {
		t.Fatal("rejected draft was not rolled back")
	}
	if err := pool.QueryRow(ctx, "SELECT pg_backend_pid()").Scan(&after); err != nil || before != after {
		t.Fatal("failed write did not return a usable connection to the pool")
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, found, err := r.Find(stopped, key); found || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read = %t, %T; want cancellation rather than a miss", found, err)
	}
}
