package grpcserver_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	inventoryv1 "example.com/shop/internal/gen/go/shop/inventory/v1"
	"example.com/shop/services/inventory/internal/domain"
	"example.com/shop/services/inventory/internal/grpcserver"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestGetStockPreservesCountAndProduct(t *testing.T) {
	const id = "P-42"
	for _, count := range []int64{0, 7} {
		server := grpcserver.Server{Stock: domain.Stock{Units: func(_ context.Context, key string) (int64, error) {
			if key != id {
				t.Fatalf("looked up %q, want %q", key, id)
			}
			return count, nil
		}}}
		got, err := server.GetStock(t.Context(), &inventoryv1.GetStockRequest{ProductId: id})
		if err != nil || got.GetProductId() != id || got.UnitsOnHand == nil || got.GetUnitsOnHand() != count {
			t.Errorf("GetStock(%q) = %v, %v, want explicit count %d", id, got, err, count)
		}
	}
}

func TestGetStockRejectsBeforeRead(t *testing.T) {
	server := grpcserver.Server{Stock: domain.Stock{Units: func(context.Context, string) (int64, error) {
		t.Fatal("unexpected stock lookup")
		return 0, nil
	}}}
	expired, cancel := context.WithDeadline(t.Context(), time.Unix(1, 0))
	defer cancel()
	for _, tc := range []struct {
		ctx  context.Context
		req  *inventoryv1.GetStockRequest
		want codes.Code
	}{
		{t.Context(), nil, codes.InvalidArgument},
		{t.Context(), &inventoryv1.GetStockRequest{ProductId: "bad id"}, codes.InvalidArgument},
		{expired, &inventoryv1.GetStockRequest{ProductId: "p1"}, codes.DeadlineExceeded},
	} {
		got, err := server.GetStock(tc.ctx, tc.req)
		if got != nil || status.Code(err) != tc.want {
			t.Errorf("GetStock(%v) = %v, %v, want %v", tc.req, got, err, tc.want)
		}
	}
}

func TestGetStockHidesDependencyFailures(t *testing.T) {
	const marker = "private-test-value"
	for _, tc := range []struct {
		count int64
		err   error
		want  codes.Code
	}{
		{-1, nil, codes.DataLoss},
		{7, fmt.Errorf("%s: %w", marker, domain.ErrNotFound), codes.NotFound},
		{7, errors.New(marker), codes.Unavailable},
	} {
		server := grpcserver.Server{Stock: domain.Stock{Units: func(context.Context, string) (int64, error) {
			return tc.count, tc.err
		}}}
		got, err := server.GetStock(t.Context(), &inventoryv1.GetStockRequest{ProductId: marker})
		if got != nil || status.Code(err) != tc.want || strings.Contains(err.Error(), marker) {
			t.Errorf("GetStock = %v, %v, want safe %v", got, err, tc.want)
		}
	}
}

func TestGetStockDiscardsResultAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := grpcserver.Server{Stock: domain.Stock{Units: func(call context.Context, _ string) (int64, error) {
		cancel()
		if !errors.Is(call.Err(), context.Canceled) {
			t.Fatal("stock lookup lost cancellation")
		}
		return 7, nil
	}}}
	got, err := server.GetStock(ctx, &inventoryv1.GetStockRequest{ProductId: "p1"})
	if got != nil || status.Code(err) != codes.Canceled {
		t.Fatalf("canceled GetStock = %v, %v", got, err)
	}
}
