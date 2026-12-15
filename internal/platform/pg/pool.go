package pg

import (
	"context"
	"crypto/tls"
	"errors"
	"strings"
	"time"

	"example.com/shop/internal/platform/server"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Open(ctx context.Context, dsn string, maxConns int32) (*pgxpool.Pool, error) {
	return open(ctx, dsn, maxConns, false)
}

func OpenVerified(ctx context.Context, dsn string, maxConns int32) (*pgxpool.Pool, error) {
	return open(ctx, dsn, maxConns, true)
}

func CloseStep(pool *pgxpool.Pool) server.Step {
	return server.Step{Name: "database", Run: func(context.Context) error {
		pool.Close()
		return nil
	}}
}

func verifiedTLS(cfg *pgxpool.Config) bool {
	valid := func(tc *tls.Config) bool {
		return tc != nil && tc.ServerName != "" && !tc.InsecureSkipVerify
	}
	for _, alt := range cfg.ConnConfig.Fallbacks {
		if !valid(alt.TLSConfig) {
			return false
		}
	}
	return valid(cfg.ConnConfig.TLSConfig)
}

func open(ctx context.Context, dsn string, maxConns int32, requireTLS bool) (*pgxpool.Pool, error) {
	if ctx == nil {
		return nil, errors.New("postgres: startup deadline required")
	}
	if _, ok := ctx.Deadline(); !ok {
		return nil, errors.New("postgres: startup deadline required")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cfg, err := poolConfig(dsn, maxConns)
	if err != nil {
		return nil, err
	}
	if requireTLS && !verifiedTLS(cfg) {
		return nil, errors.New("postgres: verified TLS required on all targets")
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, errors.New("postgres: cannot create pool")
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		return nil, errors.New("postgres: startup ping failed")
	}
	return pool, nil
}

func poolConfig(dsn string, maxConns int32) (*pgxpool.Config, error) {
	if strings.TrimSpace(dsn) == "" {
		return nil, errors.New("postgres: DSN required")
	}
	if maxConns < 1 || maxConns > 1024 {
		return nil, errors.New("postgres: max connections must be between 1 and 1024")
	}
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, errors.New("postgres: invalid connection configuration")
	}
	cfg.MaxConns = maxConns

	if cfg.MinConns != 0 || cfg.MinIdleConns != 0 {
		return nil, errors.New("postgres: background connection minima must be zero")
	}

	if cfg.HealthCheckPeriod <= 0 || cfg.MaxConnIdleTime < 0 || cfg.MaxConnLifetime < 0 || cfg.MaxConnLifetimeJitter < 0 || cfg.PingTimeout < 0 {
		return nil, errors.New("postgres: invalid pool duration")
	}
	const connectLimit = 5 * time.Second
	if cfg.ConnConfig.ConnectTimeout <= 0 || cfg.ConnConfig.ConnectTimeout > connectLimit {
		cfg.ConnConfig.ConnectTimeout = connectLimit
	}
	return cfg, nil
}
