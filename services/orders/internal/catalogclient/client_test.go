package catalogclient_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/services/orders/internal/catalogclient"
	"example.com/shop/services/orders/internal/orders"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type rpcFunc func(context.Context, *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error)

func (f rpcFunc) GetProduct(ctx context.Context, in *catalogv1.GetProductRequest, _ ...grpc.CallOption) (*catalogv1.GetProductResponse, error) {
	return f(ctx, in)
}

func product() *catalogv1.GetProductResponse {
	return &catalogv1.GetProductResponse{ProductId: "P._-1", Title: "Tea", UnitPriceMinor: new(int64(1250)), Currency: "RUB"}
}

func TestSnapshot(t *testing.T) {
	for _, tc := range []struct {
		name  string
		price int64
	}{{"paid", 1250}, {"free", 0}} {
		t.Run(tc.name, func(t *testing.T) {
			rpc := rpcFunc(func(_ context.Context, in *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
				if in.GetProductId() != "P._-1" {
					t.Fatalf("requested ID = %q", in.GetProductId())
				}
				reply := product()
				reply.UnitPriceMinor = &tc.price
				return reply, nil
			})
			got, err := catalogclient.New(rpc, time.Second).GetProduct(t.Context(), "P._-1")
			want := orders.ItemSnapshot{ProductID: "P._-1", Title: "Tea", UnitPriceMinor: tc.price, Currency: "RUB"}
			if err != nil || got != want {
				t.Fatalf("snapshot = %+v, %v; want %+v", got, err, want)
			}
		})
	}
}

func TestDisplayTitle(t *testing.T) {
	for _, tt := range []struct{ display, want string }{
		{"", "Tea"}, {"Tea 100 g", "Tea 100 g"},
	} {
		rpc := rpcFunc(func(context.Context, *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
			r := product()
			r.DisplayTitle = &tt.display
			return r, nil
		})
		got, err := catalogclient.New(rpc, time.Second).GetProduct(t.Context(), "P._-1")
		if err != nil || got.Title != tt.want {
			t.Fatalf("display %q: title %q, err %v", tt.display, got.Title, err)
		}
	}
}

func TestInvalidCatalogReply(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*catalogv1.GetProductResponse)
	}{
		{"nil", nil}, {"wrong ID", func(r *catalogv1.GetProductResponse) { r.ProductId = "p._-1" }},
		{"NUL in display title", func(r *catalogv1.GetProductResponse) { r.DisplayTitle = new("bad\x00title") }},
		{"absent price", func(r *catalogv1.GetProductResponse) { r.UnitPriceMinor = nil }}, {"negative price", func(r *catalogv1.GetProductResponse) { r.UnitPriceMinor = new(int64(-1)) }},
		{"blank title", func(r *catalogv1.GetProductResponse) { r.Title = "\u2002\t" }}, {"invalid UTF8 title", func(r *catalogv1.GetProductResponse) { r.Title = "\xff" }}, {"NUL in title", func(r *catalogv1.GetProductResponse) { r.Title = "tea\x00" }},
		{"other currency", func(r *catalogv1.GetProductResponse) { r.Currency = "USD" }}, {"lowercase currency", func(r *catalogv1.GetProductResponse) { r.Currency = "rub" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rpc := rpcFunc(func(context.Context, *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
				if tc.change == nil {
					return nil, nil
				}
				r := product()
				tc.change(r)
				return r, nil
			})
			got, err := catalogclient.New(rpc, time.Second).GetProduct(t.Context(), "P._-1")
			if got != (orders.ItemSnapshot{}) || !errors.Is(err, orders.ErrInvalidCatalogReply) {
				t.Fatalf("snapshot = %+v, %v", got, err)
			}
		})
	}
}

func TestRPCError(t *testing.T) {
	const canary = "sensitive-test-marker"
	for _, tc := range []struct {
		code codes.Code
		want error
	}{{codes.NotFound, orders.ErrProductNotFound}, {codes.Unavailable, orders.ErrCatalogUnavailable}, {codes.DeadlineExceeded, context.DeadlineExceeded}, {codes.Canceled, context.Canceled}, {codes.Internal, orders.ErrCatalogUnavailable}, {codes.PermissionDenied, orders.ErrCatalogUnavailable}} {
		t.Run(tc.code.String(), func(t *testing.T) {
			calls := 0
			rpc := rpcFunc(func(context.Context, *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
				calls++
				return product(), status.Error(tc.code, canary)
			})
			got, err := catalogclient.New(rpc, time.Second).GetProduct(t.Context(), "P._-1")
			if calls != 1 || got != (orders.ItemSnapshot{}) || !errors.Is(err, tc.want) || strings.Contains(err.Error(), canary) {
				t.Fatalf("%d calls: snapshot = %+v, %v", calls, got, err)
			}
		})
	}
}

func TestDeadlineBudget(t *testing.T) {
	const ms = time.Millisecond
	for _, tc := range []struct {
		name                  string
		parent, timeout, want time.Duration
	}{{"no parent deadline", 0, 500 * ms, 500 * ms}, {"local cap", 2 * time.Second, 500 * ms, 500 * ms}, {"reserve for write", 800 * ms, time.Second, 700 * ms}, {"short parent", 30 * ms, time.Second, 15 * ms}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := t.Context()
				if tc.parent != 0 {
					var cancel context.CancelFunc
					ctx, cancel = context.WithTimeout(ctx, tc.parent)
					defer cancel()
				}
				calls := 0
				rpc := rpcFunc(func(child context.Context, _ *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
					calls++
					deadline, ok := child.Deadline()
					if !ok || time.Until(deadline) != tc.want {
						t.Fatalf("budget = %v, want %v", time.Until(deadline), tc.want)
					}
					<-child.Done()
					return nil, status.Error(codes.Unavailable, "transport stopped")
				})
				got, err := catalogclient.New(rpc, tc.timeout).GetProduct(ctx, "P._-1")
				if calls != 1 || got != (orders.ItemSnapshot{}) || !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
					t.Fatalf("%d RPC calls, snapshot = %+v, %v; parent error = %v", calls, got, err, ctx.Err())
				}
			})
		})
	}
}

func TestParentCancellationDuringRPC(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	rpc := rpcFunc(func(child context.Context, _ *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
		cancel()
		if child.Err() != context.Canceled {
			t.Fatal("RPC context not canceled")
		}
		return product(), nil
	})
	got, err := catalogclient.New(rpc, time.Second).GetProduct(ctx, "P._-1")
	if got != (orders.ItemSnapshot{}) || !errors.Is(err, context.Canceled) {
		t.Fatalf("snapshot = %+v, %v", got, err)
	}
}

func TestNoRPC(t *testing.T) {
	rpc := rpcFunc(func(context.Context, *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
		t.Fatal("unexpected RPC")
		return nil, nil
	})
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx     context.Context
		timeout time.Duration
		id      string
		want    error
	}{{t.Context(), time.Second, "bad id", orders.ErrInvalidRequest}, {t.Context(), 0, "p1", context.DeadlineExceeded}, {canceled, time.Second, "p1", context.Canceled}} {
		got, err := catalogclient.New(rpc, tc.timeout).GetProduct(tc.ctx, tc.id)
		if got != (orders.ItemSnapshot{}) || !errors.Is(err, tc.want) {
			t.Errorf("snapshot = %+v, %v; want %v", got, err, tc.want)
		}
	}
}
