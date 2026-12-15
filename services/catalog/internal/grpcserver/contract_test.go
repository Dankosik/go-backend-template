package grpcserver_test

import (
	"context"
	"testing"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/internal/platform/testkit/rpctest"
	"example.com/shop/services/catalog/internal/catalog"
	"example.com/shop/services/catalog/internal/grpcserver"
	"google.golang.org/grpc"
)

func TestCatalogTransport(t *testing.T) {
	rpctest.Check(t, rpctest.Unary{
		Valid: "p1",
		Register: func(rpc *grpc.Server) {
			catalogv1.RegisterCatalogServiceServer(rpc, grpcserver.New(lookupFunc(func(_ context.Context, id string) (catalog.Product, error) {
				return catalog.Product{ProductID: id, Title: "Tea", Currency: "RUB"}, nil
			})))
		},
		Call: func(ctx context.Context, conn grpc.ClientConnInterface, id string) error {
			_, err := catalogv1.NewCatalogServiceClient(conn).GetProduct(ctx, &catalogv1.GetProductRequest{ProductId: id})
			return err
		},
	})
}
