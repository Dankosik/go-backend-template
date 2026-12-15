package app

import (
	"context"
	"errors"
	"net/http"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/bootstrap/pgapp"
	"example.com/shop/internal/platform/httpx"
	"example.com/shop/services/orders/internal/catalogclient"
	"example.com/shop/services/orders/internal/diagnostics"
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
		var confirmed func(context.Context, bool)
		if c.ExportEnabled() {
			confirmed, err = draftConfirmation()
			if err != nil {
				return bootstrap.API{}, errors.New("telemetry initialization failed")
			}
		}
		conn, err := c.catalog.Connect(app)
		if err != nil {
			return bootstrap.API{}, err
		}
		lookup := catalogclient.New(catalogv1.NewCatalogServiceClient(conn), c.catalog.Timeout)
		repo := postgres.New(pool)
		svc := orders.NewWithConfirmation(repo, lookup, confirmed)
		svc.Record = diagnostics.Record
		handler := httpapi.New(svc, localDemoBuyer, c.http.Timeout)
		api := httpx.NewServer(handler, "POST /orders", app.Admission(), c.http.Timeout)
		return bootstrap.API{Addr: c.http.Addr, Transport: api, Ready: repo.Ready}, nil
	})
}

func localDemoBuyer(*http.Request) (string, error) {
	return "demo-buyer", nil
}
