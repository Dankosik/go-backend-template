package grpcx

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"example.com/shop/internal/platform/logtest"
	"example.com/shop/internal/platform/server"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestGuardUnary(t *testing.T) {
	var logs bytes.Buffer
	logtest.SetDefault(t, slog.New(slog.NewTextHandler(&logs, nil)))
	const secret = "PRIVATE-CANARY"
	admission := server.NewAdmission(1)
	guard := guardUnary(admission, "catalog")
	calls := 0
	next := func(_ context.Context, req any) (any, error) {
		calls++
		return req, nil
	}
	reply, err := guard(t.Context(), secret, nil, func(ctx context.Context, req any) (any, error) {
		got, err := guard(ctx, req, nil, next)
		s, ok := status.FromError(err)
		if got != nil || !ok || s.Code() != codes.ResourceExhausted || s.Message() != "catalog overloaded" || calls != 0 {
			t.Error("saturated RPC reached the handler or returned the wrong status")
		}
		if s := admission.Snapshot(); s.Active != 1 || s.Rejected != 1 {
			t.Errorf("during rejection: %+v", s)
		}
		panic(secret)
	})
	if reply != nil || status.Code(err) != codes.Internal || strings.Contains(err.Error(), secret) ||
		strings.Contains(logs.String(), secret) || !strings.Contains(logs.String(), "level=ERROR") {
		t.Fatal("expected a safe internal error and log")
	}
	got, err := guard(t.Context(), "retry", nil, next)
	if err != nil || got != "retry" || calls != 1 {
		t.Fatal("RPC panic leaked a slot")
	}
	_, err = guard(t.Context(), "missing", nil, func(context.Context, any) (any, error) {
		return nil, status.Error(codes.NotFound, "missing")
	})
	if status.Code(err) != codes.NotFound {
		t.Fatal("ordinary failure changed status")
	}
	if _, err := guard(t.Context(), "next", nil, next); err != nil {
		t.Fatal("RPC error leaked a slot")
	}
	for _, limit := range []int{0, 2} {
		allow := guardUnary(server.NewAdmission(limit), "catalog")
		got, err = allow(t.Context(), "nested", nil, func(ctx context.Context, req any) (any, error) {
			return allow(ctx, req, nil, next)
		})
		if err != nil || got != "nested" {
			t.Errorf("limit %d rejected concurrent RPCs", limit)
		}
	}
	if s := admission.Snapshot(); s.Active != 0 || s.Rejected != 1 {
		t.Errorf("after panic, error and retries: %+v", s)
	}
}
