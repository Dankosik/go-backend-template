package worker_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/logtest"
	"example.com/shop/internal/platform/server"
	"example.com/shop/internal/platform/worker"
)

func TestStartRequiresLiveStartupAndValidOptions(t *testing.T) {
	var app bootstrap.App
	job := func(context.Context) error { return nil }
	opts := worker.Options{Name: "refresh", Interval: time.Second, Timeout: time.Second}
	expired, cancel := context.WithCancel(t.Context())
	cancel()
	if ready, err := worker.Start(expired, &app, opts, job); ready != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("registered a worker after canceled startup")
	}
	for _, tc := range []struct {
		name string
		app  *bootstrap.App
		opts worker.Options
		job  func(context.Context) error
	}{
		{"missing application", nil, opts, job},
		{"missing job", &app, opts, nil},
		{"blank name", &app, worker.Options{Name: " ", Interval: time.Second, Timeout: time.Second}, job},
		{"unbounded name", &app, worker.Options{Name: strings.Repeat("a", 65), Interval: time.Second, Timeout: time.Second}, job},
		{"zero interval", &app, worker.Options{Name: "refresh", Timeout: time.Second}, job},
		{"negative timeout", &app, worker.Options{Name: "refresh", Interval: time.Second, Timeout: -1}, job},
		{"zero timeout", &app, worker.Options{Name: "refresh", Interval: time.Second}, job},
	} {
		if ready, err := worker.Start(t.Context(), tc.app, tc.opts, tc.job); ready != nil || err == nil {
			t.Errorf("%s: accepted invalid worker", tc.name)
		}
	}
}

func TestPeriodicWorkerReadinessAndRecovery(t *testing.T) {
	const canary = "PRIVATE-CANARY"
	var logs bytes.Buffer
	logtest.SetDefault(t, slog.New(slog.NewTextHandler(&logs, nil)))
	cfg := bootstrap.Config{Settings: server.Settings{
		AdminAddr: "127.0.0.1:0", StartupTimeout: 3 * time.Second, ShutdownTimeout: 3 * time.Second,
	}}
	opts := worker.Options{Name: "refresh", Interval: 5 * time.Millisecond, Timeout: 150 * time.Millisecond}
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	var active atomic.Bool
	var ready func(context.Context) error
	calls := 0
	err := bootstrap.Run(ctx, cfg, func(startup context.Context, app *bootstrap.App) (bootstrap.API, error) {
		previous := time.Now()
		job := func(call context.Context) error {
			if active.Swap(true) {
				t.Error("overlapping invocations")
				stop()
				return context.Canceled
			}
			defer active.Store(false)
			if time.Since(previous) < opts.Interval || startup.Err() == nil {
				t.Error("job started before startup finished or without a full interval")
			}
			defer func() { previous = time.Now() }()
			if end, ok := call.Deadline(); !ok || time.Until(end) > opts.Timeout || call.Err() != nil {
				t.Error("job did not receive a fresh, bounded context")
			}
			calls++
			healthy := ready(t.Context()) == nil
			switch calls {
			case 1, 3, 5, 7:
				if !healthy {
					t.Errorf("call %d: unavailable at startup or after successful recovery", calls)
				}
			case 2, 4, 6:
				if healthy {
					t.Errorf("call %d: readiness recovered before the next success", calls)
				}
				return nil
			}
			switch calls {
			case 1:
				return errors.New(canary)
			case 3:
				panic(canary)
			case 5:
				<-call.Done()
				if !errors.Is(call.Err(), context.DeadlineExceeded) || ready(t.Context()) == nil {
					t.Error("timed-out job stayed ready while still running")
				}
				return nil
			default:
				stop()
				return call.Err()
			}
		}
		var err error
		ready, err = worker.Start(startup, app, opts, job)
		if err != nil {
			return bootstrap.API{}, err
		}
		probe, cancel := context.WithCancel(startup)
		cancel()
		if !errors.Is(ready(probe), context.Canceled) {
			t.Error("ignored probe cancellation")
		}
		return bootstrap.API{Ready: ready}, nil
	})
	if err != nil || calls != 7 || ready(t.Context()) == nil || active.Load() {
		t.Fatalf("worker stopped after %d calls: %v", calls, err)
	}
	for _, event := range []string{"failed", "panicked", "timed out", "completed", "canceled"} {
		if !strings.Contains(logs.String(), "worker job "+event) {
			t.Errorf("missing worker event %q: %s", event, &logs)
		}
	}
	if strings.Contains(logs.String(), canary) {
		t.Error("worker logged private error or panic text")
	}
}
