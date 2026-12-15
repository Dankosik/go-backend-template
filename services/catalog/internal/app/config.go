// Package app wires the Catalog process.
package app

import (
	"crypto/tls"

	"example.com/shop/internal/platform/pg"
	"example.com/shop/internal/platform/server"
	"google.golang.org/grpc/credentials"
)

type config struct {
	server.Settings
	db        pg.Settings
	collector string
	addr      string
	transport credentials.TransportCredentials
}

func loadConfig() (config, error) {
	var c config
	var err error
	if c.Settings, err = server.Load("127.0.0.1:8081"); err != nil {
		return c, err
	}
	if c.db, err = pg.LoadSettings(); err != nil {
		return c, err
	}
	if c.collector, err = server.CollectorEndpoint(c.Local); err != nil {
		return c, err
	}
	if c.addr, err = server.Address("GRPC_ADDR", "127.0.0.1:9090"); err != nil {
		return c, err
	}
	identity, err := server.TLS(c.Local)
	if err != nil {
		return c, err
	}
	if identity != nil {
		identity.ClientAuth = tls.RequireAndVerifyClientCert
		c.transport = credentials.NewTLS(identity)
	}
	return c, nil
}
