package app

import (
	"example.com/shop/internal/platform/bootstrap/pgapp"
	"example.com/shop/internal/platform/grpcx"
)

type config struct {
	pgapp.Config
	rpc grpcx.ServerConfig
}

func loadConfig() (config, error) {
	var c config
	var err error
	if c.Config, err = pgapp.Load("catalog", "127.0.0.1:8081"); err != nil {
		return c, err
	}
	c.rpc, err = grpcx.LoadServer(c.Local)
	return c, err
}
