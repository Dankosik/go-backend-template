package app

import (
	"errors"
	"net"
	"time"

	"example.com/shop/internal/platform/bootstrap/pgapp"
	"example.com/shop/internal/platform/grpcx"
	"example.com/shop/internal/platform/server"
	"google.golang.org/grpc/credentials"
)

type config struct {
	pgapp.Config
	addr, target                   string
	requestTimeout, catalogTimeout time.Duration
	transport                      credentials.TransportCredentials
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
	if c.addr, err = server.Address("HTTP_ADDR", "127.0.0.1:8080"); err != nil {
		return c, err
	}
	if c.target, err = server.Address("CATALOG_TARGET", "127.0.0.1:9090"); err != nil {
		return c, err
	}
	host, _, err := net.SplitHostPort(c.target)
	if err != nil || host == "" {
		return c, errors.New("CATALOG_TARGET needs a host")
	}
	if c.requestTimeout, err = server.Timeout("REQUEST_TIMEOUT", 2*time.Second); err != nil {
		return c, err
	}
	if c.catalogTimeout, err = server.Timeout("CATALOG_TIMEOUT", 500*time.Millisecond); err != nil {
		return c, err
	}
	if c.catalogTimeout >= c.requestTimeout {
		return c, errors.New("CATALOG_TIMEOUT must be shorter than REQUEST_TIMEOUT")
	}
	c.transport, err = grpcx.ClientCredentials(c.Local, host)
	return c, err
}
