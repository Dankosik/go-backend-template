package app

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"time"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/internal/platform/logging"
	"example.com/shop/internal/platform/observe"
	"example.com/shop/internal/platform/pg"
	"example.com/shop/internal/platform/pgmetrics"
	"example.com/shop/internal/platform/server"
	"example.com/shop/services/catalog/internal/catalog"
	"example.com/shop/services/catalog/internal/grpcserver"
	"example.com/shop/services/catalog/internal/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
)

// Run owns the Catalog process until cancellation or a listener failure.
// Errors contain only safe diagnostics. The caller must exit on failure.
func Run(ctx context.Context) (err error) {
	c, err := loadConfig()
	slog.SetDefault(logging.Logger(os.Stdout, "catalog", c.Version, c.Level))
	if err != nil {
		return err
	}
	startup, cancel := context.WithTimeout(ctx, c.StartupTimeout)
	defer cancel()
	flush, err := observe.Start(startup, "catalog", c.Version, c.collector)
	if err != nil {
		return errors.New("telemetry initialization failed")
	}
	var pool *pgxpool.Pool
	var listeners *server.Listeners
	defer func() {
		err = errors.Join(err, server.Shutdown(c.ShutdownTimeout, func(shutdown context.Context) error {
			var drainErr error
			if listeners != nil {
				slog.Info("draining requests")
				drainErr = listeners.Drain(shutdown)
			}
			if pool != nil {
				slog.Info("closing database pool")
				pool.Close()
			}
			if listeners != nil {
				slog.Info("flushing telemetry")
			}
			if flush(shutdown) != nil {
				slog.Warn("telemetry flush failed")
			}
			return drainErr
		}))
	}()
	open := pg.OpenVerified
	if c.Local {
		open = pg.Open
	}
	pool, err = open(startup, c.db.DatabaseURL, c.db.MaxConns)
	if err != nil {
		return errors.New("database startup failed")
	}
	if c.collector != "" {
		pgmetrics.Record(pool)
	}
	opts := []grpc.ServerOption{
		grpc.MaxRecvMsgSize(64 << 10), grpc.MaxSendMsgSize(64 << 10),
		grpc.MaxHeaderListSize(16 << 10), grpc.ConnectionTimeout(2 * time.Second),
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.UnaryInterceptor(limitRPC),
	}
	if c.transport != nil {
		opts = append(opts, grpc.Creds(c.transport))
	}
	rpc := grpc.NewServer(opts...)
	svc := catalog.New(postgres.New(pool))
	catalogv1.RegisterCatalogServiceServer(rpc, grpcserver.New(svc))

	listeners, err = server.Listen(startup, c.addr, c.AdminAddr, rpc, func(ctx context.Context) error {
		_, err := pool.Exec(ctx, "SELECT id, title, display_title, unit_price_minor, currency, published FROM public.products LIMIT 0")
		return err
	})
	if err != nil {
		rpc.Stop()
		return err
	}
	cancel()
	return listeners.Serve(ctx)
}

func limitRPC(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return next(ctx, req)
}
