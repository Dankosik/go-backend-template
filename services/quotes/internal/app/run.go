package app

import (
	"context"
	"errors"

	"example.com/shop/internal/clients/inventory"
	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/bootstrap/pgapp"
	"example.com/shop/internal/platform/httpx"
	"example.com/shop/services/quotes/internal/domain"
	"example.com/shop/services/quotes/internal/httpapi"
	"example.com/shop/services/quotes/internal/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Run(ctx context.Context) error {
	cfg, err := pgapp.Load("quotes", "127.0.0.1:8082")
	if err != nil {
		return err
	}
	if !cfg.Local {
		return errors.New("quotes demo requires APP_ENV=local")
	}
	api, err := httpx.LoadConfig()
	if err != nil {
		return err
	}
	return pgapp.Run(ctx, cfg, func(_ context.Context, app *bootstrap.App, pool *pgxpool.Pool) (bootstrap.API, error) {
		stock, err := inventory.Connect(app, cfg.Local, api.Timeout)
		if err != nil {
			return bootstrap.API{}, err
		}
		prices := postgres.Repository{Pool: pool}
		service := domain.Service{Price: prices.Price, Units: quoteUnits(stock)}
		handler := httpapi.New(service, api.Timeout)
		server := httpx.NewServer(handler, "POST /quotes", app.Admission(), api.Timeout)
		return bootstrap.API{Addr: api.Addr, Transport: server, Ready: prices.Ready}, nil
	})
}

func quoteUnits(stock *inventory.Client) func(context.Context, string) (int64, error) {
	return func(ctx context.Context, id string) (int64, error) {
		units, err := stock.Units(ctx, id)
		switch {
		case errors.Is(err, inventory.ErrNotFound):
			return 0, domain.ErrNotFound
		case errors.Is(err, inventory.ErrInvalidReply):
			return 0, domain.ErrInvalidStock
		case errors.Is(err, inventory.ErrUnavailable):
			return 0, domain.ErrUnavailable
		default:
			return units, err
		}
	}
}
