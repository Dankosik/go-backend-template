package app

import (
	"context"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/bootstrap/pgapp"
	"example.com/shop/internal/platform/grpcx"
	"example.com/shop/services/catalog/internal/catalog"
	"example.com/shop/services/catalog/internal/grpcserver"
	"example.com/shop/services/catalog/internal/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Run(ctx context.Context) error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	return pgapp.Run(ctx, c.Config, func(_ context.Context, _ *bootstrap.App, pool *pgxpool.Pool) (bootstrap.API, error) {
		repo := postgres.New(pool)
		svc := catalog.New(repo)
		rpc := grpcx.NewUnaryServer("catalog", c.transport, c.MaxInFlight, grpcserver.MaxResponseBytes)
		catalogv1.RegisterCatalogServiceServer(rpc, grpcserver.New(svc))
		return bootstrap.API{Addr: c.addr, Transport: rpc, Ready: repo.Ready}, nil
	})
}
