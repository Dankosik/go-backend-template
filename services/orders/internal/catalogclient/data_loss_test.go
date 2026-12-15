package catalogclient_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/services/orders/internal/catalogclient"
	"example.com/shop/services/orders/internal/orders"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestCatalogDataLoss(t *testing.T) {
	for _, tc := range []struct {
		name   string
		cancel bool
		want   error
	}{
		{"invalid product", false, orders.ErrInvalidCatalogReply},
		{"canceled during lookup", true, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			rpc := rpcFunc(func(context.Context, *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
				calls++
				if tc.cancel {
					cancel()
				}
				return product(), status.Error(codes.DataLoss, "private-catalog-error")
			})
			got, err := catalogclient.New(rpc, time.Second).GetProduct(ctx, "P._-1")
			if calls != 1 || got != (orders.ItemSnapshot{}) || !errors.Is(err, tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatalf("%d calls, snapshot = %+v, error = %v", calls, got, err)
			}
		})
	}
}

func TestMalformedNonemptyDisplayTitle(t *testing.T) {
	for _, title := range []string{"\u2002\t", "private\xff"} {
		rpc := rpcFunc(func(context.Context, *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
			r := product()
			r.DisplayTitle = &title
			return r, nil
		})
		got, err := catalogclient.New(rpc, time.Second).GetProduct(t.Context(), "P._-1")
		if got != (orders.ItemSnapshot{}) || !errors.Is(err, orders.ErrInvalidCatalogReply) {
			t.Fatalf("malformed display title %q, snapshot = %+v, error = %v", title, got, err)
		}
	}
}
