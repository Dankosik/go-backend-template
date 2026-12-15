//go:build integration

package pgmetrics_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/observe"
	"example.com/shop/internal/platform/pg"
	"example.com/shop/internal/platform/pgmetrics"
	collectormetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"
)

func TestBusyPoolSignals(t *testing.T) {
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "OTEL_EXPORTER_OTLP_") {
			t.Setenv(name, "")
		}
	}
	t.Setenv("SERVICE_INSTANCE_ID", "")
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "60000")
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "private.marker=synthetic-secret")
	payload := make(chan []byte, 1)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if r.URL.Path == "/v1/metrics" {
			select {
			case payload <- data:
			default:
				t.Error("unexpected extra export")
			}
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer collector.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	stop, err := observe.Start(ctx, "orders", "test", collector.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if stop != nil {
			_ = stop(ctx)
		}
	}()
	pool, err := pg.Open(ctx, os.Getenv("ORDERS_DATABASE_URL"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var warnings bytes.Buffer
	defer log.SetOutput(log.Writer())
	defer log.SetFlags(log.Flags())
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&warnings, &slog.HandlerOptions{Level: slog.LevelWarn})))
	pgmetrics.Record(pool)
	if warnings.Len() > 0 {
		t.Fatal("unexpected warning during metric registration")
	}
	held, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal("acquire failed")
	}
	defer held.Release()

	before := pool.Stat().EmptyAcquireWaitTime()
	waiting, end := context.WithTimeout(ctx, 100*time.Millisecond)
	defer end()
	conn, err := pool.Acquire(waiting)
	if conn != nil {
		conn.Release()
		t.Fatal("second simultaneous lease")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected acquire deadline, got %T", err)
	}
	if err := stop(ctx); err != nil {
		t.Fatal(err)
	}
	stop = nil
	var msg collectormetrics.ExportMetricsServiceRequest
	select {
	case data := <-payload:
		if bytes.Contains(data, []byte("synthetic-secret")) {
			t.Fatal("resource marker leaked")
		}
		if err := proto.Unmarshal(data, &msg); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("no final metrics export")
	}
	got := make(map[string]int64)
	for _, res := range msg.ResourceMetrics {
		for _, scope := range res.ScopeMetrics {
			for _, m := range scope.Metrics {
				if !strings.HasPrefix(m.Name, "pgxpool.") {
					continue
				}
				points := append(m.GetSum().GetDataPoints(), m.GetGauge().GetDataPoints()...)
				if len(points) != 1 || len(points[0].Attributes) != 0 {
					t.Fatalf("unexpected dimensions for %s", m.Name)
				}
				got[m.Name] = points[0].GetAsInt()
			}
		}
	}
	for name, want := range map[string]int64{
		"pgxpool.max_connections": 1, "pgxpool.acquired_connections": 1,
		"pgxpool.canceled_acquires": 1, "pgxpool.empty_acquire_wait_time": before.Nanoseconds(),
	} {
		if value, ok := got[name]; !ok || value != want {
			t.Errorf("%s = %d, present=%t, want %d", name, value, ok, want)
		}
	}
}
