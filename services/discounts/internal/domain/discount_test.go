package domain_test

import (
	"errors"
	"math"
	"testing"

	"example.com/shop/services/discounts/internal/domain"
)

func TestDiscountTiers(t *testing.T) {
	for _, tc := range []struct {
		subtotal, want int64
		wantErr        error
	}{
		{-1, 0, domain.ErrAmount},
		{0, 0, domain.ErrAmount},
		{1, 0, nil},
		{49_999, 0, nil},
		{50_000, 2_500, nil},
		{99_999, 4_999, nil},
		{100_000, 10_000, nil},
		{100_019, 10_001, nil},
		{math.MaxInt64, 922_337_203_685_477_580, nil},
	} {
		got, err := domain.Discount(tc.subtotal)
		if got != tc.want || !errors.Is(err, tc.wantErr) {
			t.Errorf("Discount(%d) = %d, %v, want %d, %v", tc.subtotal, got, err, tc.want, tc.wantErr)
		}
	}
}
