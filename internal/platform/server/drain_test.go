package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestReadinessDrainDelay(t *testing.T) {
	t.Setenv("APP_ENV", "local")
	t.Setenv("SHUTDOWN_TIMEOUT", "1s")
	for raw, want := range map[string]time.Duration{"": 0, "0": 0, "0s": 0, "999ms": 999 * time.Millisecond} {
		t.Setenv("READINESS_DRAIN_DELAY", raw)
		got, err := Load(":8081")
		if err != nil || got.ReadinessDrainDelay != want {
			t.Errorf("delay %q: got %s, %v", raw, got.ReadinessDrainDelay, err)
		}
	}
	for _, raw := range []string{"-1ns", "1s", "2s", "SYNTHETIC-CANARY"} {
		t.Setenv("READINESS_DRAIN_DELAY", raw)
		if _, err := Load(":8081"); err == nil || !strings.Contains(err.Error(), "READINESS_DRAIN_DELAY") || strings.Contains(err.Error(), "SYNTHETIC-CANARY") {
			t.Errorf("expected safe rejection of delay %q", raw)
		}
	}
}

func TestPublicBindFailureReleasesAdmin(t *testing.T) {
	check := func(context.Context) error { return nil }
	first, err := ListenAdmin(t.Context(), loopback, check)
	if err != nil {
		t.Fatal(err)
	}
	addr := first.admin.Addr().String()
	if err := first.admin.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(t.Context(), addr, addr, NewHTTP(http.NotFoundHandler(), time.Second), check); err == nil {
		t.Fatal("duplicate listener address accepted")
	}
	retry, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal("admin listener leaked after partial startup", err)
	}
	_ = retry.Close()
}

func TestAdminStaysLiveThroughPublicDrain(t *testing.T) {
	for _, mode := range []string{"admin", "both"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			check := func(context.Context) error { return nil }
			var l *Listeners
			var err error
			api := heldDrain{NewHTTP(http.NotFoundHandler(), time.Second), make(chan struct{}), make(chan struct{})}
			if mode == "admin" {
				l, err = ListenAdmin(ctx, loopback, check)
			} else {
				l, err = Listen(ctx, loopback, loopback, api, check)
			}
			if err != nil {
				t.Fatal(err)
			}
			signal, stop := context.WithCancel(ctx)
			defer stop()
			result := make(chan error, 1)
			go func() { result <- l.Serve(signal) }()
			client := &http.Client{Timeout: time.Second}
			defer client.CloseIdleConnections()
			probe := func(path string, want int) {
				t.Helper()
				res, err := client.Do(getRequest(t, ctx, "http://"+l.admin.Addr().String()+path))
				if err != nil {
					t.Fatal(err)
				}
				_ = res.Body.Close()
				if res.StatusCode != want {
					t.Errorf("%s: got %d, want %d", path, res.StatusCode, want)
				}
			}
			probe("/readyz", 200)
			stop()
			if err := <-result; err != nil {
				t.Fatal(err)
			}
			probe("/readyz", 503)
			probe("/livez", 200)
			go func() { result <- Shutdown(3*time.Second, l.DrainStep(0)) }()
			if mode == "both" {
				select {
				case <-api.started:
				case <-ctx.Done():
					t.Fatal("public drain did not start")
				}
				probe("/readyz", 503)
				probe("/livez", 200)
				close(api.release)
			}
			if err := <-result; err != nil {
				t.Fatal(err)
			}
		})
	}
}

type heldDrain struct {
	Transport
	started, release chan struct{}
}

func (s heldDrain) GracefulStop() {
	close(s.started)
	<-s.release
	s.Transport.GracefulStop()
}

func TestDrainRequiresDeadline(t *testing.T) {
	l := new(Listeners)
	if err := l.Drain(context.Background()); err == nil {
		t.Fatal("drain accepted an unbounded context")
	}
}

func TestLongDelayAllowsIdleShutdown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := &Listeners{health: NewHTTP(http.NotFoundHandler(), time.Second)}
		start := time.Now()
		if err := Shutdown(10*time.Second, l.DrainStep(9*time.Second)); err != nil || time.Since(start) != 9*time.Second {
			t.Fatalf("idle shutdown after %s, error %v", time.Since(start), err)
		}
	})
}

func TestDrainReservesCleanupAfterDelay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := heldDrain{blockedTransport{stopped: make(chan struct{})}, make(chan struct{}), make(chan struct{})}
		l := &Listeners{public: api, health: blockedTransport{stopped: make(chan struct{})}}
		start := time.Now()
		result := make(chan error, 1)
		go func() { result <- Shutdown(10*time.Second, l.DrainStep(3*time.Second)) }()
		<-api.started
		if elapsed := time.Since(start); elapsed != 3*time.Second {
			t.Errorf("public drain started after %s", elapsed)
		}
		close(api.release)
		if err := <-result; err == nil || time.Since(start) != 8600*time.Millisecond {
			t.Fatalf("forced shutdown after %s, error %v", time.Since(start), err)
		}
	})
}

func TestDrainBoundedWhenHandlerIgnoresForce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		api := heldDrain{blockedTransport{stopped: make(chan struct{})}, make(chan struct{}), make(chan struct{})}
		defer close(api.release)
		l := &Listeners{public: api, health: blockedTransport{stopped: make(chan struct{})}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := l.Drain(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected drain deadline, got %v", err)
		}
	})
}

type blockedStop struct {
	Transport
	release chan struct{}
}

func (s blockedStop) GracefulStop() { <-s.release }
func (s blockedStop) Stop()         { <-s.release }

func TestDrainBoundsBlockedStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		l := &Listeners{health: blockedStop{release: release}}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := l.DrainStep(900 * time.Millisecond).Run(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("expected a bounded wait for force, got %v", err)
		}
	})
}
