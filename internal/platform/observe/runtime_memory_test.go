package observe

import (
	"math"
	"testing"
)

func TestRuntimeMemoryUsed(t *testing.T) {
	for _, tc := range []struct {
		total, released uint64
		want            int64
		valid           bool
	}{
		{96, 32, 64, true},
		{96, 96, 0, true},
		{96, 97, 0, false},
		{math.MaxInt64 + 1, 1, math.MaxInt64, true},
		{math.MaxInt64 + 1, 0, 0, false},
	} {
		if got, ok := runtimeMemoryUsed(tc.total, tc.released); got != tc.want || ok != tc.valid {
			t.Errorf("total=%d released=%d got (%d, %t), want (%d, %t)", tc.total, tc.released, got, ok, tc.want, tc.valid)
		}
	}
}
