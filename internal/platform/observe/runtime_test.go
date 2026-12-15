package observe_test

import (
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/debug"
	"testing"

	"example.com/shop/internal/platform/observe"
	"go.opentelemetry.io/otel"
	collectormetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

func TestRuntimeMetrics(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		checkRuntimeExport(t, "", metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE)
	})
	t.Run("delta", func(t *testing.T) {
		checkRuntimeExport(t, "delta", metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_DELTA)
	})
}

func checkRuntimeExport(t *testing.T, preference string, counterTemporality metricspb.AggregationTemporality) {
	clearCollectorSettings(t)
	t.Setenv(otlpPrefix+"METRICS_TEMPORALITY_PREFERENCE", preference)
	t.Setenv("OTEL_METRIC_EXPORT_INTERVAL", "3600000")
	t.Setenv("OTEL_METRIC_EXPORT_MAX_BATCH_SIZE", "")
	t.Setenv("OTEL_GO_X_OBSERVABILITY", "false")
	defer otel.SetMeterProvider(otel.GetMeterProvider())
	defer otel.SetTracerProvider(otel.GetTracerProvider())
	defer otel.SetTextMapPropagator(otel.GetTextMapPropagator())
	defer otel.SetErrorHandler(otel.GetErrorHandler())
	defer debug.SetMemoryLimit(debug.SetMemoryLimit(2 << 30))
	defer debug.SetGCPercent(debug.SetGCPercent(100))

	payload := make(chan []byte, 1)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/metrics" {
			t.Errorf("unexpected export to %s", r.URL.Path)
			return
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		select {
		case payload <- data:
		default:
			t.Error("multiple exports for one collection")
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
	provider, ok := otel.GetMeterProvider().(interface{ ForceFlush(context.Context) error })
	if !ok {
		t.Fatal("cannot flush the active meter provider")
	}
	for _, tc := range []struct {
		name     string
		gc       int
		limit    int64
		shutdown bool
	}{
		{"zero GOGC", 0, 1 << 30, false},
		{"disabled GOGC", -1, 1 << 30, false},
		{"unlimited memory", 73, math.MaxInt64, false},
		{"shutdown", 275, 1<<54 + 7, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			debug.SetMemoryLimit(tc.limit)
			debug.SetGCPercent(tc.gc)
			runtime.GC()
			collect := provider.ForceFlush
			if tc.shutdown {
				collect, stop = stop, nil
			}
			var before, after runtime.MemStats
			runtime.ReadMemStats(&before)
			if err := collect(t.Context()); err != nil {
				t.Fatal(err)
			}
			runtime.ReadMemStats(&after)
			var req collectormetrics.ExportMetricsServiceRequest
			select {
			case data := <-payload:
				if err := proto.Unmarshal(data, &req); err != nil {
					t.Fatal(err)
				}
			default:
				t.Fatal("missing runtime metrics export")
			}
			points := runtimePoints(t, &req, tc.gc >= 0, tc.limit != math.MaxInt64, counterTemporality)
			if got, want := points["go.processor.limit"].GetAsInt(), int64(runtime.GOMAXPROCS(0)); got != want {
				t.Errorf("processor limit = %d, want %d", got, want)
			}
			if tc.gc >= 0 && points["go.config.gogc"].GetAsInt() != int64(tc.gc) {
				t.Errorf("expected effective GOGC %d", tc.gc)
			}
			if tc.limit != math.MaxInt64 && points["go.memory.limit"].GetAsInt() != tc.limit {
				t.Errorf("expected effective memory limit %d", tc.limit)
			}
			if preference == "delta" {
				return
			}
			if got := uint64(points["go.memory.allocated"].GetAsInt()); got < before.TotalAlloc || got > after.TotalAlloc {
				t.Errorf("allocated bytes %d outside [%d, %d]", got, before.TotalAlloc, after.TotalAlloc)
			}
			if got := points["go.memory.gc.cycles"].GetAsInt(); got < int64(before.NumGC) || got > int64(after.NumGC) {
				t.Errorf("GC cycles %d outside [%d, %d]", got, before.NumGC, after.NumGC)
			}
		})
	}
}

func runtimePoints(t *testing.T, req *collectormetrics.ExportMetricsServiceRequest, gcEnabled, limited bool, counterTemporality metricspb.AggregationTemporality) map[string]*metricspb.NumberDataPoint {
	t.Helper()
	const (
		upDown = iota
		counter
		gauge
	)
	want := map[string]struct {
		unit string
		kind int
	}{
		"go.processor.limit":                    {"{thread}", upDown},
		"go.config.gogc":                        {"%", upDown},
		"go.memory.limit":                       {"By", upDown},
		"go.memory.used":                        {"By", upDown},
		"go.memory.gc.goal":                     {"By", upDown},
		"shop.go.memory.gc.live":                {"By", upDown},
		"go.goroutine.count":                    {"{goroutine}", upDown},
		"shop.go.goroutine.runnable":            {"{goroutine}", upDown},
		"shop.go.thread.count":                  {"{thread}", upDown},
		"shop.go.gc.limiter.last_enabled_cycle": {"{gc_cycle}", gauge},
		"go.memory.allocated":                   {"By", counter},
		"go.memory.gc.cycles":                   {"{gc_cycle}", counter},
		"shop.go.gc.cpu.time":                   {"s", counter},
		"shop.go.gc.mark.idle.time":             {"s", counter},
		"shop.go.gc.mark.assist.time":           {"s", counter},
		"shop.go.mutex.wait.time":               {"s", counter},
	}
	if !gcEnabled {
		delete(want, "go.config.gogc")
	}
	if !limited {
		delete(want, "go.memory.limit")
	}
	if len(req.ResourceMetrics) != 1 {
		t.Fatalf("got %d metric resources, want one", len(req.ResourceMetrics))
	}
	got := make(map[string]*metricspb.NumberDataPoint)
	for _, scope := range req.ResourceMetrics[0].ScopeMetrics {
		for _, m := range scope.Metrics {
			spec, ok := want[m.Name]
			if !ok {
				t.Errorf("unexpected or duplicate metric %q", m.Name)
				continue
			}
			delete(want, m.Name)
			if m.Unit != spec.unit {
				t.Errorf("%s unit = %q, want %q", m.Name, m.Unit, spec.unit)
			}
			points := m.GetGauge().GetDataPoints()
			if spec.kind != gauge {
				sum := m.GetSum()
				temporality := metricspb.AggregationTemporality_AGGREGATION_TEMPORALITY_CUMULATIVE
				if spec.kind == counter {
					temporality = counterTemporality
				}
				if sum == nil || sum.IsMonotonic != (spec.kind == counter) || sum.AggregationTemporality != temporality {
					t.Errorf("%s: wrong sum kind or temporality", m.Name)
				}
				points = sum.GetDataPoints()
			}
			if len(points) != 1 || len(points[0].Attributes) != 0 || len(points[0].Exemplars) != 0 {
				t.Errorf("%s: expected one point without attributes or exemplars", m.Name)
				continue
			}
			p := points[0]
			if spec.unit == "s" {
				if v, ok := p.Value.(*metricspb.NumberDataPoint_AsDouble); !ok || v.AsDouble < 0 || math.IsNaN(v.AsDouble) || math.IsInf(v.AsDouble, 0) {
					t.Errorf("%s: expected finite nonnegative double", m.Name)
				}
			} else if v, ok := p.Value.(*metricspb.NumberDataPoint_AsInt); !ok || v.AsInt < 0 {
				t.Errorf("%s: expected nonnegative integer", m.Name)
			}
			got[m.Name] = p
		}
	}
	for name := range want {
		t.Errorf("missing metric %q", name)
	}
	return got
}
