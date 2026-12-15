package app

import (
	"errors"

	"example.com/shop/internal/platform/bootstrap/pgapp"
	"example.com/shop/internal/platform/grpcx"
	"example.com/shop/internal/platform/httpx"
)

type config struct {
	pgapp.Config
	http    httpx.Config
	catalog grpcx.ClientConfig
}

func loadConfig() (config, error) {
	var c config
	var err error
	if c.Config, err = pgapp.Load("orders", "127.0.0.1:8082"); err != nil {
		return c, err
	}
	if !c.Local {
		return c, errors.New("product authentication required outside APP_ENV=local")
	}
	if c.http, err = httpx.LoadConfig(); err != nil {
		return c, err
	}
	c.catalog, err = grpcx.LoadClient(c.Local, "CATALOG", "127.0.0.1:9090", c.http.Timeout)
	return c, err
}
