package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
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
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
)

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
	var drain, closeClient, closeDB server.Step
	defer func() {
		err = errors.Join(err, server.Shutdown(c.ShutdownTimeout, drain, closeClient, observe.FlushStep(flush), closeDB))
	}()
	open := pg.OpenVerified
	if c.Local {
		open = pg.Open
	}
	pool, err := open(startup, c.db.DatabaseURL, c.db.MaxConns)
	if err != nil {
		return errors.New("database startup failed")
	}
	closeDB = pg.CloseStep(pool)
	admission := server.NewAdmission(c.MaxInFlight)
	var confirmed func(context.Context, bool)
	if c.collector != "" {
		if err := observe.RegisterAdmission(admission); err != nil {
			return errors.New("telemetry initialization failed")
		}
		confirmed, err = draftConfirmation()
		if err != nil {
			return errors.New("telemetry initialization failed")
		}
		pgmetrics.Record(pool)
	}

	conn, err := grpc.NewClient(c.target,
		grpc.WithTransportCredentials(c.transport),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(64<<10), grpc.MaxCallSendMsgSize(64<<10)),
		grpc.WithDisableRetry(), grpc.WithDisableServiceConfig(),
	)
	if err != nil {
		return errors.New("cannot initialize catalog client")
	}
	closeClient = server.Step{Name: "catalog client", Run: func(context.Context) error {
		if conn.Close() != nil {
			slog.Warn("catalog client close failed")
		}
		return nil
	}}
	lookup := catalogclient.New(catalogv1.NewCatalogServiceClient(conn), c.catalogTimeout)
	repo := postgres.New(pool)
	svc := orders.NewWithConfirmation(repo, lookup, confirmed)
	handler := httpapi.New(svc, localDemoBuyer, c.requestTimeout)
	handler = admission.GuardHTTP(handler, httpapi.GuardError)
	api := server.NewHTTP(otelhttp.NewHandler(handler, "POST /orders"), c.requestTimeout)

	listeners, err := server.Listen(startup, c.addr, c.AdminAddr, api, repo.Ready)
	if err != nil {
		return err
	}
	drain = listeners.DrainStep(c.ReadinessDrainDelay)
	cancel()
	return listeners.Serve(ctx)
}

func localDemoBuyer(*http.Request) (string, error) {
	return "demo-buyer", nil
}
