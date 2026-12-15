package app

import (
	"example.com/shop/internal/platform/bootstrap/pgapp"
	"example.com/shop/internal/platform/grpcx"
	"example.com/shop/internal/platform/server"
	"google.golang.org/grpc/credentials"
)

type config struct {
	pgapp.Config
	addr      string
	transport credentials.TransportCredentials
}

func loadConfig() (config, error) {
	var c config
	var err error
	if c.Config, err = pgapp.Load("catalog", "127.0.0.1:8081"); err != nil {
		return c, err
	}
	if c.addr, err = server.Address("GRPC_ADDR", "127.0.0.1:9090"); err != nil {
		return c, err
	}
	c.transport, err = grpcx.ServerCredentials(c.Local)
	return c, err
}
