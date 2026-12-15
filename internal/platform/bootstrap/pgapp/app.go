package pgapp

import (
	"context"
	"errors"

	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/pg"
	"example.com/shop/internal/platform/pgmetrics"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	bootstrap.Config
	db pg.Settings
}

func Load(service, defaultAdmin string) (Config, error) {
	var c Config
	var err error
	c.Config, err = bootstrap.Load(service, defaultAdmin, func() error {
		var err error
		c.db, err = pg.LoadSettings()
		return err
	})
	return c, err
}

func Run(ctx context.Context, cfg Config, build func(context.Context, *bootstrap.App, *pgxpool.Pool) (bootstrap.API, error)) error {
	return bootstrap.Run(ctx, cfg.Config, func(startup context.Context, app *bootstrap.App) (bootstrap.API, error) {
		pool, err := pg.Open(startup, cfg.db, cfg.Local)
		if err != nil {
			return bootstrap.API{}, errors.New("database startup failed")
		}
		app.CloseDatabase(pg.CloseStep(pool))
		if cfg.ExportEnabled() {
			pgmetrics.Record(pool)
		}
		return build(startup, app, pool)
	})
}
