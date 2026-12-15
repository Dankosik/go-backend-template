package httpapp

import (
	"context"
	"errors"

	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/httpx"
)

func Local[I, O any](ctx context.Context, service, path string, op httpx.Operation[I, O]) error {
	cfg, err := bootstrap.Load(service, "127.0.0.1:8081")
	if err != nil {
		return err
	}
	if !cfg.Local {
		return errors.New("sample HTTP operation requires APP_ENV=local")
	}
	httpCfg, err := httpx.LoadConfig()
	if err != nil {
		return err
	}
	return bootstrap.Run(ctx, cfg, func(_ context.Context, app *bootstrap.App) (bootstrap.API, error) {
		op.Timeout = httpCfg.Timeout
		handler := httpx.Post(path, op)
		return bootstrap.API{Addr: httpCfg.Addr, Transport: httpx.NewServer(handler, "POST "+path, app.Admission(), httpCfg.Timeout), Ready: context.Context.Err}, nil
	})
}
