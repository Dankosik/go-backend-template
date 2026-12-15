package server

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"example.com/shop/internal/platform/logtest"
)

const loopback = "127.0.0.1:0"

func getRequest(t *testing.T, ctx context.Context, url string) *http.Request {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func TestHTTPServerBudgets(t *testing.T) {
	for _, timeout := range []time.Duration{time.Second, 5 * time.Second} {
		api := NewHTTP(http.NotFoundHandler(), timeout)
		s, ok := api.(*httpTransport)
		if !ok {
			t.Fatalf("NewHTTP returned %T, want *httpTransport", api)
		}
		if s.ReadHeaderTimeout != min(timeout, 2*time.Second) || s.ReadTimeout != timeout ||
			s.WriteTimeout != timeout+time.Second || s.IdleTimeout != 30*time.Second {
			t.Errorf("unexpected HTTP limits for request timeout %v", timeout)
		}
	}
}

type closeErrorListener struct{ net.Listener }

func (l closeErrorListener) Close() error {
	return errors.Join(l.Listener.Close(), errors.New("SYNTHETIC-CANARY"))
}

func TestGracefulStopReportsListenerFailure(t *testing.T) {
	var logs strings.Builder
	logtest.SetDefault(t, slog.New(slog.NewTextHandler(&logs, nil)))
	listener, err := net.Listen("tcp", loopback)
	if err != nil {
		t.Fatal(err)
	}
	s := NewHTTP(http.NotFoundHandler(), time.Second)
	defer s.Stop()
	done := make(chan error, 1)
	go func() { done <- s.Serve(closeErrorListener{listener}) }()
	client := &http.Client{Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	resp, err := client.Do(getRequest(t, t.Context(), "http://"+listener.Addr().String()))
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	s.GracefulStop()
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		t.Fatalf("Serve returned %v", err)
	}
	logged := logs.String()
	if !strings.Contains(logged, "level=WARN") || !strings.Contains(logged, "HTTP listener shutdown failed") || strings.Contains(logged, "SYNTHETIC-CANARY") {
		t.Fatal("expected a safe warning for the listener close failure")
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
	transport, ok := api.(*httpTransport)
	if !ok {
		t.Fatalf("NewHTTP returned %T, want *httpTransport", api)
	}
	transport.RegisterOnShutdown(func() { close(drained) })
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
		resp, err := client.Do(getRequest(t, ctx, "http://"+l.admin.Addr().String()+path))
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
	req := getRequest(t, ctx, "http://"+l.api.Addr().String())
	response := make(chan int, 1)
	go func() {
		resp, err := client.Do(req)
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
	var logs strings.Builder
	logtest.SetDefault(t, slog.New(slog.NewTextHandler(&logs, nil)))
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
	req := getRequest(t, ctx, "http://"+l.api.Addr().String())
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		client := &http.Client{Timeout: 3 * time.Second}
		if resp, err := client.Do(req); err == nil {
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
	if strings.Contains(logs.String(), "HTTP listener shutdown failed") {
		t.Fatal("forced cancellation reported as listener failure")
	}
}
