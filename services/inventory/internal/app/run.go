package app

import (
	"context"
	"errors"

	inventoryv1 "example.com/shop/internal/gen/go/shop/inventory/v1"
	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/bootstrap/pgapp"
	"example.com/shop/internal/platform/grpcx"
	"example.com/shop/services/inventory/internal/domain"
	"example.com/shop/services/inventory/internal/grpcserver"
	"example.com/shop/services/inventory/internal/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Run(ctx context.Context) error {
	cfg, err := pgapp.Load("inventory", "127.0.0.1:8081")
	if err != nil {
		return err
	}
	if !cfg.Local {
		return errors.New("inventory demo requires APP_ENV=local")
	}
	rpc, err := grpcx.LoadServer(cfg.Local)
	if err != nil {
		return err
	}
	return pgapp.Run(ctx, cfg, func(_ context.Context, app *bootstrap.App, pool *pgxpool.Pool) (bootstrap.API, error) {
		repo := postgres.Repository{Pool: pool}
		server := rpc.NewUnaryServer("inventory", app.Admission(), 64<<10)
		inventoryv1.RegisterInventoryServiceServer(server, grpcserver.Server{Stock: domain.Stock{Units: repo.Units}})
		return bootstrap.API{Addr: rpc.Addr, Transport: server, Ready: repo.Ready}, nil
	})
}
