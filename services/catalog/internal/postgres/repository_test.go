//go:build integration

package postgres_test

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"

	"example.com/shop/internal/platform/pgtest"
	"example.com/shop/services/catalog/internal/catalog"
	"example.com/shop/services/catalog/internal/postgres"
)

func TestPublishedProducts(t *testing.T) {
	ctx := pgtest.Context(t)
	config := pgtest.Config(t, "CATALOG_DATABASE_URL")
	r := postgres.New(pgtest.OpenPool(t, ctx, config))
	for _, want := range []catalog.Product{
		{ProductID: "p1", Title: "Чай", DisplayTitle: "Чай 100 г", UnitPriceMinor: 1250, Currency: "RUB"},
		{ProductID: "free", Title: "Бесплатно", UnitPriceMinor: 0, Currency: "RUB"},
	} {
		got, err := r.FindPublished(ctx, want.ProductID)
		if err != nil || got != want {
			t.Errorf("FindPublished(%q) = %+v, %T; want %+v", want.ProductID, got, err, want)
		}
	}
	for _, id := range []string{"hidden", "missing-" + rand.Text()} {
		got, err := r.FindPublished(ctx, id)
		if !errors.Is(err, catalog.ErrProductNotFound) || got != (catalog.Product{}) {
			t.Errorf("FindPublished(%q) = %+v, %T; want not found", id, got, err)
		}
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := r.FindPublished(stopped, "p1"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled lookup: got %T, want cancellation rather than a miss", err)
	}
}
