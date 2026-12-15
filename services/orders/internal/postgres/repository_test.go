//go:build integration

package postgres_test

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"testing"

	"example.com/shop/services/orders/internal/orders"
	"example.com/shop/services/orders/internal/postgres"
)

func fixture() (orders.RequestKey, orders.CreateInput, orders.ItemSnapshot) {
	return orders.RequestKey{BuyerID: "buyer", Key: rand.Text()},
		orders.CreateInput{ProductID: "p1", ExpectedPriceMinor: 1250, Currency: "RUB"},
		orders.ItemSnapshot{ProductID: "p1", Title: "Tea", UnitPriceMinor: 1250, Currency: "RUB"}
}

func TestConcurrentDuplicateAndReplay(t *testing.T) {
	ctx := testContext(t)
	pool := openPool(t, ctx, dbConfig(t, "ORDERS_DATABASE_URL"))
	r := postgres.New(pool)
	key, input, item := fixture()
	if _, found, err := r.Find(ctx, key); found || err != nil {
		t.Fatal("fresh key did not yield a confirmed miss")
	}

	var results [8]orders.StoredDraft
	var errs [len(results)]error
	var workers sync.WaitGroup
	start := make(chan struct{})
	for n := range results {
		workers.Go(func() {
			<-start
			results[n], errs[n] = r.InsertOrLoad(ctx, key, input, item)
		})
	}
	close(start)
	workers.Wait()
	winner := results[0]
	if winner.Draft.ID == "" || winner.Draft.Status != "draft" || winner.Draft.Item != item || winner.Input != input {
		t.Fatalf("wrong winner: %+v", winner)
	}
	for n := range results {
		if errs[n] != nil || results[n] != winner {
			t.Fatalf("contender %d: %+v, %T; want %+v", n, results[n], errs[n], winner)
		}
	}
	var count int
	err := pool.QueryRow(ctx, `SELECT count(*) FROM public.drafts WHERE buyer_id=$1 AND request_key=$2`, key.BuyerID, key.Key).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("duplicate submissions left %d records, error %T", count, err)
	}

	// A different proposal cannot change even the title of the winner.
	input.ProductID, item.ProductID, item.Title = "free", "free", "New title"
	input.ExpectedPriceMinor, item.UnitPriceMinor = 0, 0
	got, err := r.InsertOrLoad(ctx, key, input, item)
	if err != nil || got != winner {
		t.Fatalf("changed proposal returned %+v, %T; want original", got, err)
	}
	got, found, err := r.Find(ctx, key)
	if err != nil || !found || got != winner {
		t.Fatalf("persisted replay = %+v, %t, %T", got, found, err)
	}

	key.BuyerID = "other"
	got, err = r.InsertOrLoad(ctx, key, input, item)
	if err != nil || got.Draft.ID == "" || got.Draft.ID == winner.Draft.ID || got.Input != input || got.Draft.Item != item {
		t.Fatalf("other buyer's draft = %+v, %T", got, err)
	}
}

func TestFailureBeforeCommit(t *testing.T) {
	ctx := testContext(t)
	cfg := dbConfig(t, "ORDERS_DATABASE_URL")
	cfg.MaxConns = 1
	pool := openPool(t, ctx, cfg)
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
	got, err := r.InsertOrLoad(ctx, key, input, item)
	if got != (orders.StoredDraft{}) || err == nil || errors.Is(err, orders.ErrOutcomeUnknown) {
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
