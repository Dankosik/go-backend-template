package app

import (
	"context"
	"errors"
	"net/http"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/bootstrap/pgapp"
	"example.com/shop/internal/platform/grpcx"
	"example.com/shop/internal/platform/httpx"
	"example.com/shop/services/orders/internal/catalogclient"
	"example.com/shop/services/orders/internal/httpapi"
	"example.com/shop/services/orders/internal/orders"
	"example.com/shop/services/orders/internal/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Run(ctx context.Context) error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	return pgapp.Run(ctx, c.Config, func(_ context.Context, app *bootstrap.App, pool *pgxpool.Pool) (bootstrap.API, error) {
		conn, err := grpcx.NewClient(c.target, c.transport)
		if err != nil {
			return bootstrap.API{}, errors.New("cannot initialize catalog client")
		}
		app.CloseClient("catalog client", conn)
		lookup := catalogclient.New(catalogv1.NewCatalogServiceClient(conn), c.catalogTimeout)
		repo := postgres.New(pool)
		svc := orders.New(repo, lookup)
		handler := httpapi.New(svc, localDemoBuyer, c.requestTimeout)
		api := httpx.NewServer(handler, "POST /orders", c.MaxInFlight, c.requestTimeout)
		return bootstrap.API{Addr: c.addr, Transport: api, Ready: repo.Ready}, nil
	})
}

func localDemoBuyer(*http.Request) (string, error) {
	return "demo-buyer", nil
}
