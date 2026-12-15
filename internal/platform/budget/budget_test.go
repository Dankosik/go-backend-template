package budget_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"example.com/shop/internal/platform/budget"
)

func TestChildReservesFromRemainingBudget(t *testing.T) {
	const ms = time.Millisecond
	for _, tc := range []struct {
		name                              string
		remaining, timeout, reserve, want time.Duration
	}{
		{"caller cap", 900 * ms, 250 * ms, 100 * ms, 250 * ms},
		{"custom reserve", 400 * ms, time.Second, 75 * ms, 325 * ms},
		{"half remaining", 90 * ms, time.Second, 100 * ms, 45 * ms},
		{"no reserve", 90 * ms, time.Second, 0, 90 * ms},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				parent, stop := context.WithTimeout(t.Context(), time.Second)
				defer stop()
				time.Sleep(time.Second - tc.remaining)
				child, cancel := budget.Child(parent, tc.timeout, tc.reserve)
				defer cancel()
				if end, ok := child.Deadline(); !ok || time.Until(end) != tc.want {
					t.Fatalf("got %s, want %s", time.Until(end), tc.want)
				}
				cancel()
				if parent.Err() != nil || !errors.Is(child.Err(), context.Canceled) {
					t.Fatal("cancellation escaped the child")
				}
			})
		})
	}
}
