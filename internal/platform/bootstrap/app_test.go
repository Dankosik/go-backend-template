package bootstrap_test

import (
	"bytes"
	"context"
	"errors"
	"log"
	"log/slog"
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/logtest"
	"example.com/shop/internal/platform/server"
)

func TestLoadChecksProfileBeforeDependenciesAndExport(t *testing.T) {
	logtest.PreserveDefaults(t)
	t.Setenv("APP_ENV", "other")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318")
	missing := errors.New("missing dependency")
	load := func() error { return missing }
	if _, err := bootstrap.Load("example", "127.0.0.1:8081", load); err == nil || !strings.Contains(err.Error(), "APP_ENV") {
		t.Fatal("expected invalid process profile before dependency checks")
	}
	t.Setenv("APP_ENV", "production")
	if _, err := bootstrap.Load("example", "127.0.0.1:8081", load); !errors.Is(err, missing) {
		t.Fatal("expected missing dependency before exporter checks")
	}
	if _, err := bootstrap.Load("example", "127.0.0.1:8081"); err == nil {
		t.Fatal("accepted a plaintext production collector")
	}
	t.Setenv("APP_ENV", "local")
	if cfg, err := bootstrap.Load("example", "127.0.0.1:8081"); err != nil || !cfg.Local || !cfg.ExportEnabled() {
		t.Fatal("expected local collector")
	}
}

func TestOnlyStructuredProcessEventsReachStdout(t *testing.T) {
	logtest.PreserveDefaults(t)
	t.Setenv("APP_ENV", "local")
	t.Setenv("LOG_LEVEL", "info")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "")
	output, err := os.CreateTemp(t.TempDir(), "output")
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = output
	defer func() { os.Stdout = old }()
	defer func() { _ = output.Close() }()
	if _, err := bootstrap.Load("example", "127.0.0.1:8081"); err != nil {
		t.Fatal(err)
	}
	log.Print("SYNTHETIC-RAW-DIAGNOSTIC")
	slog.Error("startup failed")
	data, err := os.ReadFile(output.Name())
	if err != nil || bytes.Contains(data, []byte("SYNTHETIC-RAW-DIAGNOSTIC")) || !bytes.Contains(data, []byte("startup failed")) {
		t.Fatal("expected only the structured process event")
	}
}

type closeFunc func() error

func (f closeFunc) Close() error { return f() }

type unusedTransport struct {
	stop func()
}

func (*unusedTransport) Serve(net.Listener) error {
	return errors.New("unexpected serve")
}

func (*unusedTransport) GracefulStop() {}

func (s *unusedTransport) Stop() { s.stop() }

func TestFailedStartupReleasesResources(t *testing.T) {
	const private = "private-connection-data"
	for _, stage := range []string{"build", "readiness", "listen"} {
		t.Run(stage, func(t *testing.T) {
			cfg := bootstrap.Config{Settings: server.Settings{
				AdminAddr: "127.0.0.1:0", StartupTimeout: 3 * time.Second, ShutdownTimeout: 5 * time.Second,
			}}
			var logs bytes.Buffer
			logtest.SetDefault(t, slog.New(slog.NewTextHandler(&logs, nil)))
			var events []string
			var startup context.Context
			cleanupErr := errors.New("worker cleanup failed")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err := bootstrap.Run(ctx, cfg, func(start context.Context, app *bootstrap.App) (bootstrap.API, error) {
				startup = start
				app.AddWorker(func(context.Context) { t.Error("worker ran before successful bind") })
				if deadline, ok := start.Deadline(); !ok || time.Until(deadline) > cfg.StartupTimeout {
					t.Fatal("builder has no startup budget")
				}
				app.CloseDatabase(server.Step{Name: "database", Run: func(context.Context) error {
					events = append(events, "database")
					return nil
				}})
				app.OnShutdown(server.Step{Name: "worker", Run: func(ctx context.Context) error {
					events = append(events, "worker")
					if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > cfg.ShutdownTimeout || ctx.Err() != nil {
						t.Error("shutdown did not get an independent deadline")
					}
					return cleanupErr
				}})
				app.CloseClient("upstream", closeFunc(func() error {
					events = append(events, "client")
					return errors.New(private)
				}))
				api := bootstrap.API{
					Addr:      private,
					Transport: &unusedTransport{stop: func() { events = append(events, "stop") }},
					Ready: func(ctx context.Context) error {
						if ctx != start || stage == "build" {
							t.Error("unexpected readiness check")
						}
						if stage == "readiness" {
							return errors.New(private)
						}
						return nil
					},
				}
				if stage == "build" {
					cancel()
					return api, ctx.Err()
				}
				return api, nil
			})
			if !errors.Is(err, cleanupErr) || startup.Err() == nil || !slices.Equal(events, []string{"stop", "worker", "client", "database"}) {
				t.Fatalf("error=%v, events=%v, startup=%v", err, events, startup.Err())
			}
			if stage == "build" && !errors.Is(err, context.Canceled) ||
				stage == "readiness" && !strings.Contains(err.Error(), "readiness") ||
				stage == "listen" && !strings.Contains(err.Error(), "API listener") {
				t.Fatalf("lost startup failure: %v", err)
			}
			if strings.Contains(err.Error(), private) || strings.Contains(logs.String(), private) || !strings.Contains(logs.String(), "upstream close failed") {
				t.Fatalf("unsafe or missing close warning: error=%v, logs=%s", err, &logs)
			}
		})
	}
}

func TestShutdownJoinsWorkersBeforeClosingClients(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		blocked bool
	}{
		{"cooperative", 3 * time.Second, false},
		{"blocked", 250 * time.Millisecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := bootstrap.Config{Settings: server.Settings{
				AdminAddr: "127.0.0.1:0", StartupTimeout: 3 * time.Second, ShutdownTimeout: tc.timeout,
			}}
			ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
			defer stop()
			exited := make(chan struct{})
			release := make(chan struct{})
			closed := false
			err := bootstrap.Run(ctx, cfg, func(_ context.Context, app *bootstrap.App) (bootstrap.API, error) {
				app.CloseClient("upstream", closeFunc(func() error {
					select {
					case <-exited:
					default:
						t.Error("closed dependency while worker was running")
					}
					closed = true
					return nil
				}))
				app.AddWorker(func(work context.Context) {
					defer close(exited)
					stop()
					<-work.Done()
					if tc.blocked {
						<-release
					}
				})
				return bootstrap.API{Ready: func(context.Context) error { return nil }}, nil
			})
			close(release)
			select {
			case <-exited:
			case <-time.After(3 * time.Second):
				t.Fatalf("worker did not exit: %v", err)
			}
			if tc.blocked {
				if closed || !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "workers") {
					t.Fatalf("lost worker timeout or closed an active dependency: %v", err)
				}
			} else if err != nil || !closed {
				t.Fatalf("did not close the client after stopping worker: %v", err)
			}
		})
	}
}
