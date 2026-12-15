package app

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/observe"
	"example.com/shop/internal/platform/server"
	"go.opentelemetry.io/otel"
	collectormetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

func TestApplicationMetrics(t *testing.T) {
	for _, preference := range []string{"cumulative", "delta"} {
		t.Run(preference, func(t *testing.T) {
			checkApplicationMetrics(t, preference)
		})
	}
}

func checkApplicationMetrics(t *testing.T, preference string) {
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "OTEL_EXPORTER_OTLP_") {
			t.Setenv(name, "")
		}
	}
	t.Setenv("SERVICE_INSTANCE_ID", "")
	t.Setenv("OTEL_EXPORTER_OTLP_METRICS_TEMPORALITY_PREFERENCE", preference)
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "3600000")
	t.Setenv("OTEL_METRIC_EXPORT_MAX_BATCH_SIZE", "")
	defer otel.SetMeterProvider(otel.GetMeterProvider())
	defer otel.SetTracerProvider(otel.GetTracerProvider())
	defer otel.SetTextMapPropagator(otel.GetTextMapPropagator())
	defer otel.SetErrorHandler(otel.GetErrorHandler())

	payload := make(chan []byte, 1)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || r.URL.Path != "/v1/metrics" {
			t.Error("unexpected OTLP request")
			return
		}
		select {
		case payload <- data:
		default:
			t.Error("unexpected extra export")
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer collector.Close()
	stop, err := observe.Start(t.Context(), "orders", "v1", collector.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if stop != nil {
			_ = stop(t.Context())
		}
	}()
	a := server.NewAdmission(1)
	if err := observe.RegisterAdmission(a); err != nil {
		t.Fatal(err)
	}
	confirmed, err := draftConfirmation()
	if err != nil {
		t.Fatal(err)
	}
	provider, ok := otel.GetMeterProvider().(interface{ ForceFlush(context.Context) error })
	if !ok {
		t.Fatal("cannot flush meter provider")
	}
	temporality := metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
	if preference == "delta" {
		temporality = metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA
	}
	var saturated, elapsed time.Duration
	check := func(collect func(context.Context) error, rejected, created, replayed int64) {
		t.Helper()
		before := a.Snapshot()
		if err := collect(t.Context()); err != nil {
			t.Fatal(err)
		}
		after := a.Snapshot()
		full, total := checkApplicationExport(t, payload, temporality, int64(before.Active), rejected, created, replayed)
		if preference == "delta" {
			full += saturated
			total += elapsed
		}
		if full < before.Saturated || full > after.Saturated || total < before.Elapsed || total > after.Elapsed {
			t.Fatalf("saturated=%s elapsed=%s outside [%+v, %+v]", full, total, before, after)
		}
		saturated, elapsed = full, total
	}
	check(provider.ForceFlush, 0, 0, 0)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !a.TryAcquire() || a.TryAcquire() {
		t.Fatal("expected one admission and one rejection")
	}
	confirmed(ctx, true)
	confirmed(ctx, false)
	confirmed(ctx, false)
	check(provider.ForceFlush, 1, 1, 2)
	for range 2 {
		if a.TryAcquire() {
			t.Fatal("collection released a slot")
		}
	}
	a.Release()
	confirmed(ctx, true)
	confirmed(ctx, false)
	shutdown := stop
	stop = nil
	if preference == "delta" {
		check(shutdown, 2, 1, 1)
	} else {
		check(shutdown, 3, 2, 3)
	}
}

func checkApplicationExport(t *testing.T, payload <-chan []byte, temporality metricspb.AggregationTemporality, active, rejected, created, replayed int64) (time.Duration, time.Duration) {
	t.Helper()
	var req collectormetrics.ExportMetricsServiceRequest
	select {
	case data := <-payload:
		if err := proto.Unmarshal(data, &req); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("missing OTLP export")
	}
	want := map[string]struct {
		unit  string
		value int64
	}{
		"shop.server.admission.active":         {"{handler}", active},
		"shop.server.admission.limit":          {"{handler}", 1},
		"shop.server.admission.rejected":       {"{request}", rejected},
		"shop.server.admission.saturated.time": {"s", 0},
		"shop.server.admission.elapsed.time":   {"s", 0},
		"shop.orders.draft.created":            {"{draft}", created},
		"shop.orders.draft.replayed":           {"{draft}", replayed},
	}
	if created == 0 && replayed == 0 {
		delete(want, "shop.orders.draft.created")
		delete(want, "shop.orders.draft.replayed")
	}
	times := make(map[string]time.Duration)
	for _, resource := range req.ResourceMetrics {
		for _, scope := range resource.ScopeMetrics {
			for _, m := range scope.Metrics {
				spec, ok := want[m.Name]
				if !ok {
					if strings.HasPrefix(m.Name, "shop.server.admission.") || strings.HasPrefix(m.Name, "shop.orders.draft.") {
						t.Fatalf("unexpected or duplicate metric %s", m.Name)
					}
					continue
				}
				delete(want, m.Name)
				points := m.GetGauge().GetDataPoints()
				if spec.unit != "{handler}" {
					sum := m.GetSum()
					if !sum.GetIsMonotonic() || sum.GetAggregationTemporality() != temporality {
						t.Errorf("%s: wrong counter kind or temporality", m.Name)
					}
					points = sum.GetDataPoints()
				}
				if m.Unit != spec.unit || len(points) != 1 || len(points[0].Attributes) != 0 || len(points[0].Exemplars) != 0 {
					t.Fatalf("%s: expected one unlabeled point in %s without exemplars", m.Name, spec.unit)
				}
				if spec.unit == "s" {
					v, ok := points[0].Value.(*metricspb.NumberDataPoint_AsDouble)
					if !ok || !(v.AsDouble >= 0) || math.IsInf(v.AsDouble, 0) {
						t.Fatalf("%s: expected finite nonnegative seconds", m.Name)
					}
					times[m.Name] = time.Duration(math.Round(v.AsDouble * 1e9))
				} else if v, ok := points[0].Value.(*metricspb.NumberDataPoint_AsInt); !ok || v.AsInt != spec.value {
					t.Errorf("%s = %v, want %d", m.Name, points[0].Value, spec.value)
				}
			}
		}
	}
	for name := range want {
		t.Errorf("missing metric %s", name)
	}
	return times["shop.server.admission.saturated.time"], times["shop.server.admission.elapsed.time"]
}
