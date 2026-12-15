package grpcx

import (
	"time"

	"example.com/shop/internal/platform/bootstrap"
	"google.golang.org/grpc"
)

type Peer struct {
	Conn    *grpc.ClientConn
	Timeout time.Duration
}

func OpenPeer(app *bootstrap.App, local bool, prefix string, parent time.Duration) (Peer, error) {
	cfg, err := LoadClient(local, prefix, "127.0.0.1:9090", parent)
	if err != nil {
		return Peer{}, err
	}
	conn, err := cfg.Connect(app)
	if err != nil {
		return Peer{}, err
	}
	return Peer{Conn: conn, Timeout: cfg.Timeout}, nil
}
