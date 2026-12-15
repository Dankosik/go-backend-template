package rpctest

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/grpcx"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

type Unary struct {
	Register func(*grpc.Server)
	Call     func(context.Context, grpc.ClientConnInterface, string) error
	Valid    string
}

func Check(t *testing.T, endpoint Unary) {
	t.Helper()
	var sockets net.ListenConfig
	ln, err := sockets.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rpc := grpcx.NewUnaryServer("contract", nil, 2, 64<<10)
	endpoint.Register(rpc)
	done := make(chan error, 1)
	go func() { done <- rpc.Serve(ln) }()
	defer func() {
		rpc.Stop()
		if err := <-done; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Error(err)
		}
	}()
	conn, err := grpc.NewClient(ln.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallSendMsgSize(128<<10)))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	for _, tc := range []struct {
		name, input string
		want        codes.Code
	}{
		{"valid", endpoint.Valid, codes.OK}, {"empty", "", codes.InvalidArgument},
		{"oversize", strings.Repeat("a", 64<<10), codes.ResourceExhausted}, {"canceled", endpoint.Valid, codes.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if tc.want == codes.Canceled {
				cancel()
			}
			if got := status.Code(endpoint.Call(ctx, conn, tc.input)); got != tc.want {
				t.Fatalf("RPC status %v, want %v", got, tc.want)
			}
		})
	}
}
