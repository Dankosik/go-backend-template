package domain_test

import (
	"errors"
	"testing"

	"example.com/shop/services/shipping/internal/domain"
)

func TestFeeByZoneAndStartedKilogram(t *testing.T) {
	for _, tc := range []struct {
		grams   int64
		zone    string
		want    int64
		wantErr error
	}{
		{0, "local", 0, domain.ErrParcel},
		{1, "local", 250, nil},
		{1000, "local", 250, nil},
		{1001, "local", 325, nil},
		{1000, "remote", 650, nil},
		{2001, "remote", 800, nil},
		{30_000, "remote", 2_825, nil},
		{30_001, "remote", 0, domain.ErrParcel},
		{500, "international", 0, domain.ErrParcel},
		{500, "", 0, domain.ErrParcel},
	} {
		got, err := domain.Fee(tc.grams, tc.zone)
		if got != tc.want || !errors.Is(err, tc.wantErr) {
			t.Errorf("Fee(%d, %q) = %d, %v, want %d, %v", tc.grams, tc.zone, got, err, tc.want, tc.wantErr)
		}
	}
}
