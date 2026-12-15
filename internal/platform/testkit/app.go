//go:build integration

package testkit

import (
	"context"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"example.com/shop/internal/platform/logtest"
)

type App struct {
	API, Admin string
}

func LocalApp(t *testing.T, address string) App {
	t.Helper()
	logtest.PreserveDefaults(t)
	for _, k := range []string{"LOG_LEVEL", "DB_MAX_CONNS", "STARTUP_TIMEOUT", "SHUTDOWN_TIMEOUT", "READINESS_DRAIN_DELAY",
		"MAX_IN_FLIGHT", "TLS_CA_FILE", "TLS_CERT_FILE", "TLS_KEY_FILE", "OTEL_EXPORTER_OTLP_ENDPOINT"} {
		t.Setenv(k, "")
	}
	t.Setenv("APP_ENV", "local")
	var sockets net.ListenConfig
	for _, key := range []string{address, "ADMIN_ADDR"} {
		if key == "" {
			continue
		}
		listener, err := sockets.Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = listener.Close() }()
		t.Setenv(key, listener.Addr().String())
	}
	return App{API: os.Getenv(address), Admin: os.Getenv("ADMIN_ADDR")}
}

func (a App) Start(t *testing.T, run func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var err error
	go func() {
		err = run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
			if err != nil {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(12 * time.Second):
			t.Fatal("Run did not return after cancellation")
		}
		probe, stop := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer stop()
		var sockets net.ListenConfig
		for _, addr := range []string{a.API, a.Admin} {
			if addr == "" {
				continue
			}
			listener, err := sockets.Listen(probe, "tcp", addr)
			if err != nil {
				t.Errorf("listener still bound after Run: %v", err)
				continue
			}
			_ = listener.Close()
		}
	})
	dialer := net.Dialer{Timeout: time.Second}
	timeout := time.After(6 * time.Second)
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for {
		select {
		case <-done:
			t.Fatalf("Run exited during startup: %v", err)
		case <-timeout:
			t.Fatal("admin listener did not start")
		case <-poll.C:
			if conn, err := dialer.DialContext(ctx, "tcp", a.Admin); err == nil {
				_ = conn.Close()
				a.CheckHealth(t)
				return
			}
		}
	}
}

func (a App) CheckHealth(t *testing.T) {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	for _, path := range []string{"/livez", "/readyz"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+a.Admin+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s returned %s", path, resp.Status)
		}
	}
}
