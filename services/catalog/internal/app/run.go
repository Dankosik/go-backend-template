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
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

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
	var drain, closeDB server.Step
	defer func() {
		err = errors.Join(err, server.Shutdown(c.ShutdownTimeout, drain, observe.FlushStep(flush), closeDB))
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
	if c.collector != "" {
		if err := observe.RegisterAdmission(admission); err != nil {
			return errors.New("telemetry initialization failed")
		}
		pgmetrics.Record(pool)
	}
	opts := []grpc.ServerOption{
		grpc.MaxRecvMsgSize(64 << 10), grpc.MaxSendMsgSize(grpcserver.MaxResponseBytes),
		grpc.MaxHeaderListSize(16 << 10), grpc.ConnectionTimeout(2 * time.Second),
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(guardUnary(admission), limitRPC),
	}
	if c.transport != nil {
		opts = append(opts, grpc.Creds(c.transport))
	}
	rpc := grpc.NewServer(opts...)
	repo := postgres.New(pool)
	svc := catalog.New(repo)
	catalogv1.RegisterCatalogServiceServer(rpc, grpcserver.New(svc))

	listeners, err := server.Listen(startup, c.addr, c.AdminAddr, rpc, repo.Ready)
	if err != nil {
		rpc.Stop()
		return err
	}
	drain = listeners.DrainStep(c.ReadinessDrainDelay)
	cancel()
	return listeners.Serve(ctx)
}

func guardUnary(admission *server.Admission) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (reply any, err error) {
		if !admission.TryAcquire() {
			return nil, status.Error(codes.ResourceExhausted, "catalog overloaded")
		}
		defer admission.Release()
		defer func() {
			if recover() != nil {
				slog.ErrorContext(ctx, "RPC handler panicked")
				reply, err = nil, status.Error(codes.Internal, "internal error")
			}
		}()
		return next(ctx, req)
	}
}

func limitRPC(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return next(ctx, req)
}
