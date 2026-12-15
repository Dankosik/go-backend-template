package grpcx_test

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/grpcx"
	"example.com/shop/internal/platform/observe"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	health "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
)

func clearCredentials(t *testing.T) {
	t.Helper()
	for _, key := range []string{"TLS_CA_FILE", "TLS_CERT_FILE", "TLS_KEY_FILE"} {
		t.Setenv(key, "")
	}
}

func TestClientRefusesMissingIdentity(t *testing.T) {
	clearCredentials(t)
	if creds, err := grpcx.ServerCredentials(false); creds != nil || err == nil {
		t.Fatal("enabled cleartext server in production")
	}
	if creds, err := grpcx.ClientCredentials(false, "service"); creds != nil || err == nil {
		t.Fatal("enabled cleartext in production")
	}
	if creds, err := grpcx.ClientCredentials(true, ""); creds != nil || err == nil {
		t.Fatal("accepted missing server identity")
	}
	if conn, err := grpcx.NewClient("private:1234", nil); conn != nil || err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("expected safe credentials failure, got %v", err)
	}
}

func TestLocalRejectsIncompleteIdentity(t *testing.T) {
	clearCredentials(t)
	t.Setenv("TLS_KEY_FILE", "SYNTHETIC-CANARY")
	if _, err := grpcx.ServerCredentials(true); err == nil || strings.Contains(err.Error(), "CANARY") {
		t.Fatal("missing or unsafe server identity error")
	}
	if _, err := grpcx.ClientCredentials(true, "peer"); err == nil || strings.Contains(err.Error(), "CANARY") {
		t.Fatal("missing or unsafe client identity error")
	}
}

type healthProbe struct {
	health.UnimplementedHealthServer
	check func(context.Context, string)
}

func (s healthProbe) Check(ctx context.Context, req *health.HealthCheckRequest) (*health.HealthCheckResponse, error) {
	s.check(ctx, req.Service)
	if req.Service == "large-reply" {
		return &health.HealthCheckResponse{Status: health.HealthCheckResponse_SERVING}, nil
	}
	return &health.HealthCheckResponse{}, nil
}

func TestUnaryTransportLimitsAndTrace(t *testing.T) {
	clearCredentials(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	stop, err := observe.Start(ctx, "test", "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stop(t.Context()) }()
	ctx, parent := otel.Tracer("test").Start(ctx, "request")
	defer parent.End()
	server := grpcx.NewUnaryServer("probe", nil, 1, 1)
	health.RegisterHealthServer(server, healthProbe{check: func(ctx context.Context, service string) {
		if service != "large-reply" && service != "ok" {
			t.Error("oversized request reached the handler")
		}
		span := trace.SpanContextFromContext(ctx)
		if !span.IsValid() || span.TraceID() != parent.SpanContext().TraceID() || span.SpanID() == parent.SpanContext().SpanID() {
			t.Error("missing or disconnected RPC server span")
		}
		if end, ok := ctx.Deadline(); !ok || time.Until(end) > 2*time.Second {
			t.Error("missing server deadline")
		}
	}})
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	defer func() {
		server.Stop()
		if err := <-served; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Errorf("listener: %v", err)
		}
	}()
	creds, err := grpcx.ClientCredentials(true, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpcx.NewClient(listener.Addr().String(), creds)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	client := health.NewHealthClient(conn)
	for _, tc := range []struct {
		name, service string
		want          codes.Code
	}{
		{"oversized request", strings.Repeat("x", 64<<10), codes.ResourceExhausted},
		{"oversized reply", "large-reply", codes.ResourceExhausted},
		{"normal", "ok", codes.OK},
	} {
		_, err := client.Check(ctx, &health.HealthCheckRequest{Service: tc.service}, grpc.MaxCallSendMsgSize(128<<10))
		if status.Code(err) != tc.want {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
}
