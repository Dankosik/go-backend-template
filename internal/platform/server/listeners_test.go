package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	health "google.golang.org/grpc/health/grpc_health_v1"
)

const loopback = "127.0.0.1:0"

func TestHTTPServerBudgets(t *testing.T) {
	for _, timeout := range []time.Duration{time.Second, 5 * time.Second} {
		s := NewHTTP(http.NotFoundHandler(), timeout).(*httpTransport)
		if s.ReadHeaderTimeout != min(timeout, 2*time.Second) || s.ReadTimeout != timeout ||
			s.WriteTimeout != timeout+time.Second || s.IdleTimeout != 30*time.Second {
			t.Errorf("unexpected HTTP limits for request timeout %v", timeout)
		}
	}
}

type blockedTransport struct {
	Transport
	stopped chan struct{}
}

func (s blockedTransport) GracefulStop() { <-s.stopped }
func (s blockedTransport) Stop()         { close(s.stopped) }

func TestDrainReservesCleanupTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := &Listeners{
			public: blockedTransport{stopped: make(chan struct{})},
			health: blockedTransport{stopped: make(chan struct{})},
		}
		start := time.Now()
		if err := Shutdown(10*time.Second, Step{"requests", l.Drain}); err == nil || time.Since(start) != 8*time.Second {
			t.Fatalf("forced shutdown after %s, error %v", time.Since(start), err)
		}
	})
}

func TestShutdownIdentifiesBlockedStep(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		start := time.Now()
		err := Shutdown(time.Second, Step{}, Step{"requests", func(context.Context) error {
			time.Sleep(700 * time.Millisecond)
			return nil
		}}, Step{"telemetry", func(context.Context) error {
			<-release
			return nil
		}})
		if time.Since(start) != time.Second {
			t.Fatal("shutdown budget reset between steps")
		}
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "telemetry") {
			t.Fatalf("missing shutdown stage and deadline: %v", err)
		}
	})
}

func TestListenRollback(t *testing.T) {
	occupied, err := net.Listen("tcp", loopback)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = occupied.Close() }()
	free, err := net.Listen("tcp", loopback)
	if err != nil {
		t.Fatal(err)
	}
	addr := free.Addr().String()
	if err := free.Close(); err != nil {
		t.Fatal(err)
	}
	api := NewHTTP(http.NotFoundHandler(), time.Second)
	_, err = Listen(t.Context(), addr, loopback, api, func(context.Context) error { return errors.New("SYNTHETIC-CANARY") })
	if err == nil || strings.Contains(err.Error(), "SYNTHETIC-CANARY") {
		t.Fatal("failed schema check must reject startup without exposing driver text")
	}
	_, err = Listen(t.Context(), addr, occupied.Addr().String(), api, func(context.Context) error { return nil })
	if err == nil {
		t.Fatal("startup succeeded without admin listener")
	}
	retry, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal("API listener leaked after partial startup", err)
	}
	_ = retry.Close()
}

func TestReadinessAndGracefulDrain(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var unavailable atomic.Bool
	check := func(context.Context) error {
		if unavailable.Load() {
			return errors.New("db down")
		}
		return nil
	}
	accepted := make(chan struct{})
	drained := make(chan struct{})
	api := NewHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(accepted)
		select {
		case <-drained:
			w.WriteHeader(http.StatusCreated)
		case <-r.Context().Done():
			w.WriteHeader(http.StatusRequestTimeout)
		}
	}), 3*time.Second)
	api.(*httpTransport).RegisterOnShutdown(func() { close(drained) })
	l, err := Listen(ctx, loopback, loopback, api, check)
	if err != nil {
		t.Fatal(err)
	}
	signal, stop := context.WithCancel(ctx)
	defer stop()
	result := make(chan error, 1)
	go func() { result <- l.Serve(signal) }()
	client := &http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	probe := func(path string, want int) {
		t.Helper()
		resp, err := client.Get("http://" + l.admin.Addr().String() + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Fatalf("%s: got %d, want %d", path, resp.StatusCode, want)
		}
	}
	probe("/readyz", 200)
	unavailable.Store(true)
	probe("/readyz", 503)
	probe("/livez", 200)
	unavailable.Store(false)
	probe("/readyz", 200)
	response := make(chan int, 1)
	go func() {
		resp, err := client.Get("http://" + l.api.Addr().String())
		if err != nil {
			response <- 0
			return
		}
		_ = resp.Body.Close()
		response <- resp.StatusCode
	}()
	select {
	case <-accepted:
	case <-ctx.Done():
		t.Fatal("handler did not start")
	}
	stop()
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	probe("/readyz", 503)
	if err := Shutdown(2*time.Second, Step{"requests", l.Drain}); err != nil {
		t.Fatal(err)
	}
	if got := <-response; got != 201 {
		t.Fatalf("accepted request interrupted: status %d", got)
	}
}

func TestListenerFailureForcesStuckRequest(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	started := make(chan struct{})
	canceled := make(chan struct{})
	api := NewHTTP(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(canceled)
	}), 3*time.Second)
	l, err := Listen(ctx, loopback, loopback, api, func(context.Context) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error, 1)
	go func() { result <- l.Serve(ctx) }()
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		client := &http.Client{Timeout: 3 * time.Second}
		if resp, err := client.Get("http://" + l.api.Addr().String()); err == nil {
			_ = resp.Body.Close()
		}
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("handler did not start")
	}
	_ = l.admin.Close()
	if err := <-result; err == nil {
		t.Fatal("listener failure reported as a clean stop")
	}
	err = Shutdown(500*time.Millisecond, Step{"requests", l.Drain})
	if err == nil || err.Error() != "forced shutdown" {
		t.Fatalf("expected forced drain, got %v", err)
	}
	select {
	case <-canceled:
	default:
		t.Fatal("shutdown returned before handler acknowledged cancellation")
	}
	<-clientDone
}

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
