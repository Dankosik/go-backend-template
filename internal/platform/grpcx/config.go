package grpcx

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/server"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

const defaultRPCTimeout = 2 * time.Second

type ServerConfig struct {
	Addr      string
	Timeout   time.Duration
	transport credentials.TransportCredentials
}

func LoadServer(local bool) (ServerConfig, error) {
	addr, err := server.Address("GRPC_ADDR", "127.0.0.1:9090")
	if err != nil {
		return ServerConfig{}, err
	}
	timeout, err := server.Timeout("RPC_TIMEOUT", defaultRPCTimeout)
	if err != nil {
		return ServerConfig{}, err
	}
	transport, err := ServerCredentials(local)
	if err != nil {
		return ServerConfig{}, err
	}
	return ServerConfig{Addr: addr, Timeout: timeout, transport: transport}, nil
}

type ClientConfig struct {
	peer      string
	Target    string
	Timeout   time.Duration
	transport credentials.TransportCredentials
}

func LoadClient(local bool, prefix, defaultTarget string, parent time.Duration) (ClientConfig, error) {
	if prefix == "" {
		return ClientConfig{}, errors.New("gRPC client configuration prefix required")
	}
	target, err := server.Address(prefix+"_TARGET", defaultTarget)
	if err != nil {
		return ClientConfig{}, err
	}
	host, _, err := net.SplitHostPort(target)
	if err != nil || host == "" {
		return ClientConfig{}, fmt.Errorf("%s_TARGET needs a host", prefix)
	}
	timeout, err := server.Timeout(prefix+"_TIMEOUT", 500*time.Millisecond)
	if err != nil {
		return ClientConfig{}, err
	}
	if parent > 0 && timeout >= parent {
		return ClientConfig{}, fmt.Errorf("%s_TIMEOUT must be shorter than its parent timeout", prefix)
	}
	transport, err := ClientCredentials(local, host)
	if err != nil {
		return ClientConfig{}, err
	}
	return ClientConfig{Target: target, Timeout: timeout, transport: transport, peer: strings.ToLower(prefix)}, nil
}

func (c ClientConfig) Connect(app *bootstrap.App) (*grpc.ClientConn, error) {
	if app == nil {
		return nil, errors.New("gRPC client requires an application")
	}
	conn, err := NewClient(c.Target, c.transport)
	if err != nil {
		return nil, fmt.Errorf("cannot initialize %s client", c.peer)
	}
	app.CloseClient(c.peer+" client", conn)
	return conn, nil
}
