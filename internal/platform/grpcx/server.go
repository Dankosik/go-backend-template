package grpcx

import (
	"context"
	"crypto/tls"
	"log/slog"
	"time"

	"example.com/shop/internal/platform/server"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/status"
)

const messageLimit = 64 << 10

func ServerCredentials(local bool) (credentials.TransportCredentials, error) {
	identity, err := server.TLS(local)
	if err != nil || identity == nil {
		return nil, err
	}
	identity.ClientAuth = tls.RequireAndVerifyClientCert
	return credentials.NewTLS(identity), nil
}

func NewUnaryServer(service string, creds credentials.TransportCredentials, maxInFlight, maxResponseBytes int) *grpc.Server {
	cfg := ServerConfig{Timeout: defaultRPCTimeout, transport: creds}
	return cfg.NewUnaryServer(service, maxInFlight, maxResponseBytes)
}

func (c ServerConfig) NewUnaryServer(service string, maxInFlight, maxResponseBytes int) *grpc.Server {
	if c.Timeout <= 0 {
		panic("grpcx: invalid RPC timeout")
	}
	opts := []grpc.ServerOption{
		grpc.MaxRecvMsgSize(messageLimit), grpc.MaxSendMsgSize(maxResponseBytes),
		grpc.MaxHeaderListSize(16 << 10), grpc.ConnectionTimeout(2 * time.Second),
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(guardUnary(maxInFlight, service), limitRPC(c.Timeout)),
	}
	if c.transport != nil {
		opts = append(opts, grpc.Creds(c.transport))
	}
	return grpc.NewServer(opts...)
}

func guardUnary(maxInFlight int, service string) grpc.UnaryServerInterceptor {
	slots := make(chan struct{}, maxInFlight)
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (reply any, err error) {
		start := time.Now()
		if maxInFlight > 0 {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				slog.WarnContext(ctx, "RPC overloaded", "duration", time.Since(start))
				return nil, status.Error(codes.ResourceExhausted, service+" overloaded")
			}
		}
		defer func() {
			if recover() != nil {
				slog.ErrorContext(ctx, "RPC handler panicked", "duration", time.Since(start))
				reply, err = nil, status.Error(codes.Internal, "internal error")
			}
		}()
		reply, err = next(ctx, req)
		switch status.Code(err) {
		case codes.Internal, codes.Unknown:
			slog.ErrorContext(ctx, "RPC handler failed", "duration", time.Since(start))
		}
		return reply, err
	}
}

func limitRPC(timeout time.Duration) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		return next(ctx, req)
	}
}
