package domain_test

import (
	"context"
	"errors"
	"testing"

	"example.com/shop/services/restock/internal/domain"
)

func TestRestockToTwentyBelowTen(t *testing.T) {
	for _, tc := range []struct{ onHand, want int64 }{
		{0, 20}, {7, 13}, {9, 11}, {10, 0}, {11, 0}, {21, 0},
	} {
		planner := domain.Planner{Units: func(_ context.Context, id string) (int64, error) {
			if id != "P-42" {
				t.Fatalf("unexpected product %q", id)
			}
			return tc.onHand, nil
		}}
		got, err := planner.Needed(t.Context(), "P-42")
		if err != nil || got != tc.want {
			t.Errorf("with %d units on hand, got %d, %v, want %d", tc.onHand, got, err, tc.want)
		}
	}
}

func TestNoRestockWithoutReliableCount(t *testing.T) {
	unavailable := errors.New("inventory unavailable")
	for _, tc := range []struct {
		count int64
		err   error
	}{{-1, nil}, {3, unavailable}} {
		planner := domain.Planner{Units: func(context.Context, string) (int64, error) {
			return tc.count, tc.err
		}}
		got, err := planner.Needed(t.Context(), "p1")
		if got != 0 || err == nil || tc.err != nil && !errors.Is(err, tc.err) {
			t.Errorf("inventory returned %d, %v, plan = %d, %v", tc.count, tc.err, got, err)
		}
	}
}

func TestRestockCancellationDuringLookup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	planner := domain.Planner{Units: func(call context.Context, _ string) (int64, error) {
		cancel()
		return 2, call.Err()
	}}
	if got, err := planner.Needed(ctx, "p1"); got != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled plan = %d, %v", got, err)
	}
}
