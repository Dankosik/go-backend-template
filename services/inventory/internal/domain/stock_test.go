package domain_test

import (
	"context"
	"errors"
	"testing"

	"example.com/shop/services/inventory/internal/domain"
)

func TestStockLookup(t *testing.T) {
	unavailable := errors.New("database unavailable")
	for _, tc := range []struct {
		count   int64
		readErr error
		want    int64
		wantErr error
	}{
		{0, nil, 0, nil},
		{7, nil, 7, nil},
		{-1, nil, 0, domain.ErrCorrupt},
		{0, domain.ErrNotFound, 0, domain.ErrNotFound},
		{3, unavailable, 0, unavailable},
	} {
		stock := domain.Stock{Units: func(_ context.Context, id string) (int64, error) {
			if id != "P-42" {
				t.Fatalf("unexpected product %q", id)
			}
			return tc.count, tc.readErr
		}}
		got, err := stock.Lookup(t.Context(), "P-42")
		if got != tc.want || !errors.Is(err, tc.wantErr) {
			t.Errorf("read %d, %v, Lookup = %d, %v, want %d, %v", tc.count, tc.readErr, got, err, tc.want, tc.wantErr)
		}
	}
}

func TestStockRejectsBeforeRead(t *testing.T) {
	stock := domain.Stock{Units: func(context.Context, string) (int64, error) {
		t.Fatal("unexpected stock read")
		return 0, nil
	}}
	if got, err := stock.Lookup(t.Context(), "bad id"); got != 0 || !errors.Is(err, domain.ErrInvalid) {
		t.Errorf("invalid product = %d, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := stock.Lookup(ctx, "p1"); got != 0 || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled lookup = %d, %v", got, err)
	}
}
