package server

import (
	"context"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	health "google.golang.org/grpc/health/grpc_health_v1"
)

type blockedHealth struct {
	health.UnimplementedHealthServer
	started, canceled chan struct{}
}

func (s *blockedHealth) Check(ctx context.Context, _ *health.HealthCheckRequest) (*health.HealthCheckResponse, error) {
	close(s.started)
	<-ctx.Done()
	close(s.canceled)
	return nil, ctx.Err()
}

func TestForcedShutdownInterruptsGRPC(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	rpc := grpc.NewServer()
	defer rpc.Stop()
	handler := &blockedHealth{started: make(chan struct{}), canceled: make(chan struct{})}
	health.RegisterHealthServer(rpc, handler)
	l, err := Listen(ctx, loopback, loopback, rpc, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	signal, stop := context.WithCancel(ctx)
	defer stop()
	result := make(chan error, 1)
	go func() { result <- l.Serve(signal) }()
	conn, err := grpc.NewClient(l.api.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	rpcDone := make(chan error, 1)
	go func() {
		_, err := health.NewHealthClient(conn).Check(ctx, &health.HealthCheckRequest{})
		rpcDone <- err
	}()
	select {
	case <-handler.started:
	case <-ctx.Done():
		t.Fatal("RPC did not start")
	}
	stop()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	err = Shutdown(500*time.Millisecond, Step{"requests", l.Drain})
	if err == nil || err.Error() != "forced shutdown" {
		t.Fatalf("expected forced drain, got %v", err)
	}
	select {
	case <-handler.canceled:
	default:
		t.Fatal("shutdown returned before RPC acknowledged cancellation")
	}
	if err := <-rpcDone; err == nil {
		t.Fatal("expected interrupted RPC")
	}
}
