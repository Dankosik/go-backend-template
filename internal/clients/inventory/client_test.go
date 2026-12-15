package inventory

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	inventoryv1 "example.com/shop/internal/gen/go/shop/inventory/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type stockRPC func(context.Context, *inventoryv1.GetStockRequest) (*inventoryv1.GetStockResponse, error)

func (f stockRPC) GetStock(ctx context.Context, req *inventoryv1.GetStockRequest, _ ...grpc.CallOption) (*inventoryv1.GetStockResponse, error) {
	return f(ctx, req)
}

func TestUnitsRequiresMatchingProductAndExplicitCount(t *testing.T) {
	const id = "P-42"
	for _, tc := range []struct {
		name    string
		reply   *inventoryv1.GetStockResponse
		want    int64
		wantErr error
	}{
		{"in stock", &inventoryv1.GetStockResponse{ProductId: id, UnitsOnHand: new(int64(7))}, 7, nil},
		{"out of stock", &inventoryv1.GetStockResponse{ProductId: id, UnitsOnHand: new(int64(0))}, 0, nil},
		{"missing count", &inventoryv1.GetStockResponse{ProductId: id}, 0, ErrInvalidReply},
		{"negative count", &inventoryv1.GetStockResponse{ProductId: id, UnitsOnHand: new(int64(-1))}, 0, ErrInvalidReply},
		{"wrong product", &inventoryv1.GetStockResponse{ProductId: "p-42", UnitsOnHand: new(int64(7))}, 0, ErrInvalidReply},
		{"missing product", &inventoryv1.GetStockResponse{UnitsOnHand: new(int64(7))}, 0, ErrInvalidReply},
		{"missing reply", nil, 0, ErrInvalidReply},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rpc := stockRPC(func(_ context.Context, req *inventoryv1.GetStockRequest) (*inventoryv1.GetStockResponse, error) {
				if req.GetProductId() != id {
					t.Fatalf("requested %q, want %q", req.GetProductId(), id)
				}
				return tc.reply, nil
			})
			client := Client{rpc: rpc, timeout: time.Second}
			got, err := client.Units(t.Context(), id)
			if got != tc.want || !errors.Is(err, tc.wantErr) {
				t.Fatalf("Units = %d, %v, want %d, %v", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestUnitsDiscardsPartialResultsAndHidesRPCDetails(t *testing.T) {
	const marker = "private-inventory-detail"
	for _, tc := range []struct {
		code codes.Code
		want error
	}{
		{codes.NotFound, ErrNotFound},
		{codes.DataLoss, ErrInvalidReply},
		{codes.DeadlineExceeded, context.DeadlineExceeded},
		{codes.Canceled, context.Canceled},
		{codes.Unavailable, ErrUnavailable},
		{codes.PermissionDenied, ErrUnavailable},
	} {
		calls := 0
		rpc := stockRPC(func(context.Context, *inventoryv1.GetStockRequest) (*inventoryv1.GetStockResponse, error) {
			calls++
			return &inventoryv1.GetStockResponse{ProductId: "p1", UnitsOnHand: new(int64(7))}, status.Error(tc.code, marker)
		})
		client := Client{rpc: rpc, timeout: time.Second}
		got, err := client.Units(t.Context(), "p1")
		if calls != 1 || got != 0 || !errors.Is(err, tc.want) || strings.Contains(err.Error(), marker) {
			t.Errorf("%v returned %d, %v after %d calls, want safe %v", tc.code, got, err, calls, tc.want)
		}
	}
}

func TestUnitsRejectsBeforeRPC(t *testing.T) {
	rpc := stockRPC(func(context.Context, *inventoryv1.GetStockRequest) (*inventoryv1.GetStockResponse, error) {
		t.Fatal("unexpected inventory RPC")
		return nil, nil
	})
	client := Client{rpc: rpc, timeout: time.Second}
	if got, err := client.Units(t.Context(), "bad id"); got != 0 || err == nil {
		t.Errorf("invalid product = %d, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := client.Units(ctx, "p1"); got != 0 || !errors.Is(err, context.Canceled) {
		t.Errorf("canceled request = %d, %v", got, err)
	}
}

func TestUnitsDiscardsLateSuccessAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rpc := stockRPC(func(call context.Context, req *inventoryv1.GetStockRequest) (*inventoryv1.GetStockResponse, error) {
		cancel()
		if !errors.Is(call.Err(), context.Canceled) {
			t.Fatal("inventory RPC lost parent cancellation")
		}
		return &inventoryv1.GetStockResponse{ProductId: req.GetProductId(), UnitsOnHand: new(int64(7))}, nil
	})
	client := Client{rpc: rpc, timeout: time.Second}
	if got, err := client.Units(ctx, "p1"); got != 0 || !errors.Is(err, context.Canceled) {
		t.Fatalf("late result = %d, %v", got, err)
	}
}

func TestUnitsLimitsRPCTimeWithoutCancelingParent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		const timeout = 100 * time.Millisecond
		rpc := stockRPC(func(call context.Context, _ *inventoryv1.GetStockRequest) (*inventoryv1.GetStockResponse, error) {
			end, ok := call.Deadline()
			if !ok || time.Until(end) != timeout {
				t.Fatalf("inventory deadline in %v, want %v", time.Until(end), timeout)
			}
			<-call.Done()
			return nil, status.Error(codes.Unavailable, "transport stopped")
		})
		client := Client{rpc: rpc, timeout: timeout}
		got, err := client.Units(ctx, "p1")
		if got != 0 || !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
			t.Fatalf("timed out RPC = %d, %v, parent error = %v", got, err, ctx.Err())
		}
	})
}
