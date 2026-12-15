package app

import (
	"context"
	"testing"
	"testing/synctest"
	"time"
)

func TestLimitRPC(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		short, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		for _, tc := range []struct {
			parent context.Context
			want   time.Duration
		}{{t.Context(), 2 * time.Second}, {short, time.Second}} {
			var call context.Context
			_, err := limitRPC(tc.parent, nil, nil, func(ctx context.Context, _ any) (any, error) {
				call = ctx
				end, ok := ctx.Deadline()
				if !ok || time.Until(end) != tc.want {
					t.Fatalf("RPC budget = %v, want %v", time.Until(end), tc.want)
				}
				return nil, ctx.Err()
			})
			if err != nil || call == nil || call.Err() != context.Canceled || tc.parent.Err() != nil {
				t.Fatalf("RPC did not release its own context on return: %v", err)
			}
		}
	})
}
