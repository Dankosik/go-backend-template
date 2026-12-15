package catalog_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"example.com/shop/services/catalog/internal/catalog"
)

type publishedReader func(context.Context, string) (catalog.Product, error)

func (r publishedReader) FindPublished(ctx context.Context, id string) (catalog.Product, error) {
	return r(ctx, id)
}

func TestGetProductReturnsPublishedSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		price    int64
	}{
		{"single_character", "X", 1250},
		{"free_at_maximum_id_length", strings.Repeat("aZ9._-", 21) + "A0", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			want := catalog.Product{ProductID: tc.id, Title: "Tea", UnitPriceMinor: tc.price, Currency: "RUB"}
			s := catalog.New(publishedReader(func(_ context.Context, id string) (catalog.Product, error) {
				if id != tc.id {
					t.Fatalf("FindPublished ID = %q, want %q", id, tc.id)
				}
				return want, nil
			}))
			got, err := s.GetProduct(t.Context(), tc.id)
			if err != nil || got != want {
				t.Fatalf("GetProduct = (%+v, %v), want %+v", got, err, want)
			}
		})
	}
}

func TestGetProductRefusesBeforeRead(t *testing.T) {
	s := catalog.New(publishedReader(func(_ context.Context, id string) (catalog.Product, error) {
		t.Errorf("unexpected repository read of %q", id)
		return catalog.Product{}, nil
	}))
	for _, id := range []string{"", " ", "p/1", "p\n", "p\xff", "é", strings.Repeat("a", 129)} {
		t.Run(fmt.Sprintf("invalid_%q", id), func(t *testing.T) {
			_, err := s.GetProduct(t.Context(), id)
			if !errors.Is(err, catalog.ErrInvalidProductID) {
				t.Fatalf("GetProduct error = %v, want invalid product ID", err)
			}
		})
	}
	t.Run("canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := s.GetProduct(ctx, "p1")
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("GetProduct error = %v, want canceled", err)
		}
	})
	t.Run("expired", func(t *testing.T) {
		ctx, cancel := context.WithDeadline(t.Context(), time.Unix(1, 0))
		defer cancel()
		_, err := s.GetProduct(ctx, "p1")
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("GetProduct error = %v, want deadline exceeded", err)
		}
	})
}

func TestGetProductRepositoryFailures(t *testing.T) {
	for _, tc := range []struct {
		name     string
		err      error
		notFound bool
	}{
		{"not_found", fmt.Errorf("published row: %w", catalog.ErrProductNotFound), true},
		{"database_unavailable", errors.New("database unavailable"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := catalog.New(publishedReader(func(context.Context, string) (catalog.Product, error) {
				return catalog.Product{ProductID: "p1"}, tc.err
			}))
			got, err := s.GetProduct(t.Context(), "p1")
			if got != (catalog.Product{}) || !errors.Is(err, tc.err) {
				t.Fatalf("partial product on error: %+v, %v", got, err)
			}
			if err == nil || errors.Is(err, catalog.ErrProductNotFound) != tc.notFound || errors.Is(err, catalog.ErrInvalidProductID) {
				t.Fatalf("GetProduct error = %v, want repository failure (not found: %t)", err, tc.notFound)
			}
		})
	}
}

func TestGetProductPropagatesCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s := catalog.New(publishedReader(func(depCtx context.Context, _ string) (catalog.Product, error) {
		cancel()
		return catalog.Product{}, depCtx.Err()
	}))
	_, err := s.GetProduct(ctx, "p1")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("GetProduct error = %v, want canceled", err)
	}
}
