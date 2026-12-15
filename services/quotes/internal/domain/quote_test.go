package domain_test

import (
	"context"
	"errors"
	"testing"

	"example.com/shop/services/quotes/internal/domain"
)

func TestTotalRequiresEnoughUnitsForTheSameProduct(t *testing.T) {
	unavailable := errors.New("inventory unavailable")
	for _, tc := range []struct {
		price, qty, available int64
		stockErr              error
		want                  int64
		wantErr               error
	}{
		{1250, 3, 7, nil, 3750, nil},
		{0, 1, 1, nil, 0, nil},
		{1_000_000_000, 1000, 1000, nil, 1_000_000_000_000, nil},
		{1250, 8, 7, nil, 0, domain.ErrShortage},
		{0, 1, 0, nil, 0, domain.ErrShortage},
		{1250, 1, 7, unavailable, 0, unavailable},
	} {
		var priced, checked string
		service := domain.Service{
			Price: func(_ context.Context, id string) (int64, error) {
				priced = id
				return tc.price, nil
			},
			Units: func(_ context.Context, id string) (int64, error) {
				checked = id
				return tc.available, tc.stockErr
			},
		}
		got, err := service.Total(t.Context(), "P-42", tc.qty)
		if priced != "P-42" || checked != priced || got != tc.want || !errors.Is(err, tc.wantErr) {
			t.Errorf("price for %q, stock for %q, qty %d, total = %d, %v, want %d, %v", priced, checked, tc.qty, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestTotalRejectsBeforePricing(t *testing.T) {
	unexpected := func(context.Context, string) (int64, error) {
		t.Fatal("unexpected dependency call")
		return 0, nil
	}
	service := domain.Service{Price: unexpected, Units: unexpected}
	for _, tc := range []struct {
		id  string
		qty int64
	}{{"bad id", 1}, {"p1", 0}, {"p1", 1001}} {
		if got, err := service.Total(t.Context(), tc.id, tc.qty); got != 0 || !errors.Is(err, domain.ErrQuantity) {
			t.Errorf("Total(%q, %d) = %d, %v", tc.id, tc.qty, got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := service.Total(ctx, "p1", 1); got != 0 || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled quote = %d, %v", got, err)
	}
}

func TestTotalSkipsStockAfterFailedOrCanceledPricing(t *testing.T) {
	failure := errors.New("price read failed")
	for _, tc := range []struct {
		price  int64
		err    error
		cancel bool
		want   error
	}{
		{-1, nil, false, domain.ErrPrice},
		{1_000_000_001, nil, false, domain.ErrPrice},
		{0, domain.ErrNotFound, false, domain.ErrNotFound},
		{1250, failure, false, failure},
		{1250, nil, true, context.Canceled},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		service := domain.Service{
			Price: func(context.Context, string) (int64, error) {
				if tc.cancel {
					cancel()
				}
				return tc.price, tc.err
			},
			Units: func(context.Context, string) (int64, error) {
				t.Error("unexpected stock lookup")
				return 0, nil
			},
		}
		got, err := service.Total(ctx, "p1", 1)
		cancel()
		if got != 0 || !errors.Is(err, tc.want) {
			t.Errorf("price %d, %v, total = %d, %v, want %v", tc.price, tc.err, got, err, tc.want)
		}
	}
}
