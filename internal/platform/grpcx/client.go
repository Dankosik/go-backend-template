package grpcx

import (
	"errors"

	"example.com/shop/internal/platform/server"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

func ClientCredentials(local bool, host string) (credentials.TransportCredentials, error) {
	if host == "" {
		return nil, errors.New("gRPC client requires a host")
	}
	identity, err := server.TLS(local)
	if err != nil {
		return nil, err
	}
	if identity == nil {
		return insecure.NewCredentials(), nil
	}
	identity.ServerName = host
	return credentials.NewTLS(identity), nil
}

func NewClient(target string, creds credentials.TransportCredentials) (*grpc.ClientConn, error) {
	conn, err := grpc.NewClient(target,
		grpc.WithTransportCredentials(creds),
		grpc.WithStatsHandler(otelgrpc.NewClientHandler()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(messageLimit), grpc.MaxCallSendMsgSize(messageLimit)),
		grpc.WithDisableRetry(), grpc.WithDisableServiceConfig(),
	)
	if err != nil {
		return nil, errors.New("cannot initialize gRPC client")
	}
	return conn, nil
}
