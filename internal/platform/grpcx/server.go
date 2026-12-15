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
	opts := []grpc.ServerOption{
		grpc.MaxRecvMsgSize(messageLimit), grpc.MaxSendMsgSize(maxResponseBytes),
		grpc.MaxHeaderListSize(16 << 10), grpc.ConnectionTimeout(2 * time.Second),
		grpc.StatsHandler(otelgrpc.NewServerHandler()),
		grpc.ChainUnaryInterceptor(guardUnary(maxInFlight, service), limitRPC),
	}
	if creds != nil {
		opts = append(opts, grpc.Creds(creds))
	}
	return grpc.NewServer(opts...)
}

func guardUnary(maxInFlight int, service string) grpc.UnaryServerInterceptor {
	slots := make(chan struct{}, maxInFlight)
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (reply any, err error) {
		if maxInFlight > 0 {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				return nil, status.Error(codes.ResourceExhausted, service+" overloaded")
			}
		}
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
