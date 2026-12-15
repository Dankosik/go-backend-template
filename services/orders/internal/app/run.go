package app

import (
	"context"
	"errors"
	"log/slog"
	"os"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/internal/platform/logging"
	"example.com/shop/internal/platform/observe"
	"example.com/shop/internal/platform/pg"
	"example.com/shop/internal/platform/pgmetrics"
	"example.com/shop/internal/platform/server"
	"example.com/shop/services/orders/internal/catalogclient"
	"example.com/shop/services/orders/internal/httpapi"
	"example.com/shop/services/orders/internal/orders"
	"example.com/shop/services/orders/internal/postgres"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
)

// Run owns the Orders process until cancellation or a listener failure.
// Errors contain only safe diagnostics. The caller must exit on failure.
func Run(ctx context.Context) (err error) {
	c, err := loadConfig()
	slog.SetDefault(logging.Logger(os.Stdout, "orders", c.Version, c.Level))
	if err != nil {
		return err
	}
	startup, cancel := context.WithTimeout(ctx, c.StartupTimeout)
	defer cancel()
	flush, err := observe.Start(startup, "orders", c.Version, c.collector)
	if err != nil {
		return errors.New("telemetry initialization failed")
	}
	var pool *pgxpool.Pool
	var conn *grpc.ClientConn
	var listeners *server.Listeners
	defer func() {
		err = errors.Join(err, server.Shutdown(c.ShutdownTimeout, func(shutdown context.Context) error {
			var drainErr error
			if listeners != nil {
				slog.Info("draining requests")
				drainErr = listeners.Drain(shutdown)
			}
			if conn != nil {
				slog.Info("closing catalog client")
				if conn.Close() != nil {
					slog.Warn("catalog client close failed")
				}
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
	pool, err = pg.Open(startup, c.db.DatabaseURL, c.db.MaxConns)
	if err != nil {
		return errors.New("database startup failed")
	}
	if c.collector != "" {
		pgmetrics.Record(pool)
	}

	// The lazy client keeps durable replays available during Catalog outages.
	conn, err = grpc.NewClient(c.target,
		grpc.WithTransportCredentials(c.transport),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(64<<10), grpc.MaxCallSendMsgSize(64<<10)),
		grpc.WithDisableRetry(), grpc.WithDisableServiceConfig(),
	)
	if err != nil {
		return errors.New("cannot initialize catalog client")
	}
	lookup := catalogclient.New(catalogv1.NewCatalogServiceClient(conn), c.catalogTimeout)
	repo := postgres.New(pool)
	svc := orders.New(repo, lookup)
	handler := httpapi.New(svc, "demo-buyer", c.requestTimeout)
	api := server.NewHTTP(otelhttp.NewHandler(handler, "POST /orders"), c.requestTimeout)

	listeners, err = server.Listen(startup, c.addr, c.AdminAddr, api, repo.Ready)
	if err != nil {
		return err
	}
	cancel()
	return listeners.Serve(ctx)
}
