//go:build smoke

package grpcserver_test

import (
	"context"
	"net/netip"
	"os"
	"testing"
	"time"

	inventoryv1 "example.com/shop/internal/gen/go/shop/inventory/v1"
	"example.com/shop/internal/platform/grpcx"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

func TestInventoryImage(t *testing.T) {
	target, err := netip.ParseAddrPort(os.Getenv("INVENTORY_TARGET"))
	if err != nil || !target.Addr().IsLoopback() || target.Port() == 0 {
		t.Fatal("INVENTORY_TARGET must be a loopback IP and port")
	}
	conn, err := grpcx.NewClient(target.String(), insecure.NewCredentials())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	client := inventoryv1.NewInventoryServiceClient(conn)
	for _, tc := range []struct {
		id    string
		want  codes.Code
		count int64
	}{
		{"p1", codes.OK, 7},
		{"p2", codes.OK, 0},
		{"missing", codes.NotFound, 0},
		{"bad id", codes.InvalidArgument, 0},
	} {
		got, err := client.GetStock(ctx, &inventoryv1.GetStockRequest{ProductId: tc.id})
		if status.Code(err) != tc.want || err != nil && got != nil {
			t.Fatalf("GetStock(%q) = %v, %v, want %v", tc.id, got, err, tc.want)
		}
		if err == nil && (got.GetProductId() != tc.id || got.UnitsOnHand == nil || got.GetUnitsOnHand() != tc.count) {
			t.Fatalf("GetStock(%q) = %v, want explicit count %d", tc.id, got, tc.count)
		}
	}
}
