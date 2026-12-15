package app

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"example.com/shop/internal/clients/inventory"
	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/worker"
	"example.com/shop/services/restock/internal/domain"
)

func Run(ctx context.Context) error {
	cfg, err := bootstrap.Load("restock", "127.0.0.1:8083")
	if err != nil {
		return err
	}
	if !cfg.Local {
		return errors.New("restock demo requires APP_ENV=local")
	}
	return bootstrap.Run(ctx, cfg, func(startup context.Context, app *bootstrap.App) (bootstrap.API, error) {
		opts := worker.Options{Name: "restock", Interval: time.Second, Timeout: 2 * time.Second}
		stock, err := inventory.Connect(app, cfg.Local, opts.Timeout)
		if err != nil {
			return bootstrap.API{}, err
		}
		planner := domain.Planner{Units: stock.Units}
		ready, err := worker.Start(startup, app, opts, func(job context.Context) error {
			needed, err := planner.Needed(job, "p1")
			if err == nil && needed > 0 {
				slog.InfoContext(job, "restock required")
			}
			return err
		})
		return bootstrap.API{Ready: ready}, err
	})
}
