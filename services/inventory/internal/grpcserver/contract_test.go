package grpcserver_test

import (
	"context"
	"testing"

	inventoryv1 "example.com/shop/internal/gen/go/shop/inventory/v1"
	"example.com/shop/internal/platform/testkit/rpctest"
	"example.com/shop/services/inventory/internal/domain"
	"example.com/shop/services/inventory/internal/grpcserver"
	"google.golang.org/grpc"
)

func TestInventoryTransport(t *testing.T) {
	rpctest.Check(t, rpctest.Unary{
		Valid: "p1",
		Register: func(rpc *grpc.Server) {
			inventoryv1.RegisterInventoryServiceServer(rpc, grpcserver.Server{Stock: domain.Stock{Units: func(context.Context, string) (int64, error) { return 1, nil }}})
		},
		Call: func(ctx context.Context, conn grpc.ClientConnInterface, id string) error {
			_, err := inventoryv1.NewInventoryServiceClient(conn).GetStock(ctx, &inventoryv1.GetStockRequest{ProductId: id})
			return err
		},
	})
}
