//go:build smoke

package smoke_test

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	metrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	traces "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	metricspb "go.opentelemetry.io/proto/otlp/metrics/v1"
	resource "go.opentelemetry.io/proto/otlp/resource/v1"
	trace "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

func readBatches(t *testing.T, name string, batch proto.Message, check func()) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(required(t, "SMOKE_STATE"), "otlp", name+".pb"))
	if err != nil || len(data) == 0 {
		t.Fatalf("no %s from Collector: %v", name, err)
	}
	if bytes.Contains(data, []byte(required(t, "SMOKE_MARKER"))) {
		t.Fatalf("private marker in %s", name)
	}
	for len(data) > 0 {
		if len(data) < 4 {
			t.Fatalf("incomplete %s frame header", name)
		}
		n := binary.BigEndian.Uint32(data)
		data = data[4:]
		if uint64(n) > uint64(len(data)) || proto.Unmarshal(data[:n], batch) != nil {
			t.Fatalf("invalid %s frame", name)
		}
		check()
		data = data[n:]
	}
}

func serviceName(t *testing.T, res *resource.Resource) string {
	t.Helper()
	name, instance := serviceIdentity(t, res)
	if instance != name+"-smoke" {
		t.Fatal("unexpected OTLP instance")
	}
	return name
}

func serviceIdentity(t *testing.T, res *resource.Resource) (string, string) {
	t.Helper()
	var name, instance string
	for _, a := range res.GetAttributes() {
		switch a.Key {
		case "service.name":
			name = a.Value.GetStringValue()
		case "service.instance.id":
			instance = a.Value.GetStringValue()
		}
	}
	if name != "catalog" && name != "orders" {
		t.Fatal("unexpected OTLP service identity")
	}
	return name, instance
}

func checkRuntime(t *testing.T) {
	processors := make(map[string]int64)
	final := make(map[string]map[string]float64)
	var batch metrics.ExportMetricsServiceRequest
	readBatches(t, "metrics", &batch, func() {
		for _, rm := range batch.ResourceMetrics {
			name, instance := serviceIdentity(t, rm.Resource)
			limited := instance == name+"-limited"
			if !limited && instance != name+"-smoke" {
				t.Fatal("unexpected runtime instance")
			}
			values := make(map[string]int64)
			final[instance] = admissionPoints(t, rm)
			if name == "catalog" {
				for key := range final[instance] {
					if strings.HasPrefix(key, "shop.orders.") {
						t.Fatalf("Catalog exported Orders metric %s", key)
					}
				}
			}
			for _, scope := range rm.ScopeMetrics {
				for _, m := range scope.Metrics {
					switch m.Name {
					case "go.processor.limit", "go.config.gogc", "go.memory.limit":
						points := m.GetSum().GetDataPoints()
						_, duplicate := values[m.Name]
						if duplicate || len(points) != 1 || len(points[0].Attributes) != 0 {
							t.Fatalf("%s: expected one unlabelled %s", instance, m.Name)
						}
						values[m.Name] = points[0].GetAsInt()
					}
				}
			}
			if values["go.config.gogc"] != 100 || values["go.processor.limit"] < 1 {
				t.Fatalf("%s: unexpected runtime settings %v", instance, values)
			}
			if limit, present := values["go.memory.limit"]; present != limited || limited && limit != 192<<20 {
				t.Fatalf("%s: unexpected memory limit %d, present=%t", instance, limit, present)
			}
			p := values["go.processor.limit"]
			if previous, ok := processors[instance]; ok && previous != p {
				t.Fatalf("%s: parallelism changed from %d to %d during the run", instance, previous, p)
			}
			processors[instance] = p
		}
	})
	for _, name := range []string{"orders", "catalog"} {
		control, limited := processors[name+"-smoke"], processors[name+"-limited"]
		if control < 1 || limited != min(control, 2) {
			t.Fatalf("%s: unexpected processor limits, control=%d limited=%d", name, control, limited)
		}
		t.Logf("%s: GOMAXPROCS %d → %d, GOGC 100, GOMEMLIMIT 192MiB", name, control, limited)
		if control <= 2 {
			t.Log("Quota detection is inconclusive with two or fewer available CPUs")
		}
	}
	for instance, points := range final {
		const prefix = "shop.server.admission."
		for _, key := range []string{"active", "limit", "rejected", "saturated.time", "elapsed.time"} {
			if _, ok := points[prefix+key]; !ok {
				t.Fatalf("%s: missing admission metric %s", instance, key)
			}
		}
		elapsed, full := points[prefix+"elapsed.time"], points[prefix+"saturated.time"]
		if points[prefix+"active"] != 0 || !(elapsed > 0 && full >= 0 && full <= elapsed) {
			t.Fatalf("%s: invalid final admission state %v", instance, points)
		}
		if strings.HasSuffix(instance, "-smoke") {
			if points[prefix+"limit"] != 0 || points[prefix+"rejected"] != 0 || full != 0 {
				t.Fatalf("%s: unexpected limit or saturation %v", instance, points)
			}
			continue
		}
		if points[prefix+"limit"] != 1 || full == 0 {
			t.Fatalf("%s: expected time at the one-handler limit, got %v", instance, points)
		}
		if instance == "orders-limited" {
			if points[prefix+"rejected"] < 1 || points["shop.orders.draft.created"] != 2 || points["shop.orders.draft.replayed"] != 1 {
				t.Fatalf("expected refusal, two new drafts and one replay, got %v", points)
			}
		} else if points[prefix+"rejected"] != 0 {
			t.Fatal("serial calls to Catalog should not be refused")
		}
	}
}

func admissionPoints(t *testing.T, rm *metricspb.ResourceMetrics) map[string]float64 {
	t.Helper()
	values := make(map[string]float64)
	for _, scope := range rm.ScopeMetrics {
		for _, m := range scope.Metrics {
			if !strings.HasPrefix(m.Name, "shop.server.admission.") && !strings.HasPrefix(m.Name, "shop.orders.draft.") {
				continue
			}
			points := m.GetSum().GetDataPoints()
			if m.Name == "shop.server.admission.active" || m.Name == "shop.server.admission.limit" {
				points = m.GetGauge().GetDataPoints()
			} else if !m.GetSum().GetIsMonotonic() {
				t.Fatalf("expected a counter for %s", m.Name)
			}
			if _, seen := values[m.Name]; seen || len(points) != 1 || len(points[0].Attributes) != 0 || len(points[0].Exemplars) != 0 {
				t.Fatalf("expected one unlabelled point for %s", m.Name)
			}
			if strings.HasSuffix(m.Name, ".time") {
				values[m.Name] = points[0].GetAsDouble()
			} else if v, ok := points[0].Value.(*metricspb.NumberDataPoint_AsInt); ok {
				values[m.Name] = float64(v.AsInt)
			} else {
				t.Fatalf("expected integer metric %s", m.Name)
			}
		}
	}
	return values
}

func checkTelemetry(t *testing.T) {
	id := required(t, "SMOKE_TRACE")
	spans := make(map[string]*trace.Span)
	var batch traces.ExportTraceServiceRequest
	readBatches(t, "traces", &batch, func() {
		for _, rs := range batch.ResourceSpans {
			service := serviceName(t, rs.Resource)
			for _, scope := range rs.ScopeSpans {
				for _, span := range scope.Spans {
					if hex.EncodeToString(span.TraceId) != id {
						continue
					}
					key := service + "/" + span.Kind.String()
					if spans[key] != nil || len(span.SpanId) != 8 {
						t.Fatalf("unexpected span for %s", key)
					}
					spans[key] = span
				}
			}
		}
	})
	parent := "0011223344556677"
	for _, key := range []string{"orders/SPAN_KIND_SERVER", "orders/SPAN_KIND_CLIENT", "catalog/SPAN_KIND_SERVER"} {
		s := spans[key]
		if s == nil || hex.EncodeToString(s.ParentSpanId) != parent {
			t.Fatalf("missing or unlinked span for %s", key)
		}
		parent = hex.EncodeToString(s.SpanId)
	}
	if len(spans) != 3 {
		t.Fatalf("expected three spans, got %d", len(spans))
	}

	seen := map[string]bool{}
	var signals metrics.ExportMetricsServiceRequest
	readBatches(t, "metrics", &signals, func() {
		for _, rm := range signals.ResourceMetrics {
			service := serviceName(t, rm.Resource)
			for _, scope := range rm.ScopeMetrics {
				for _, m := range scope.Metrics {
					key := service + "/" + m.Name
					if strings.HasPrefix(m.Name, "pgxpool.") {
						if len(m.GetSum().GetDataPoints())+len(m.GetGauge().GetDataPoints()) > 0 {
							seen[key] = true
						}
						continue
					}
					for _, point := range m.GetHistogram().GetDataPoints() {
						if point.Count > 0 {
							seen[key] = true
						}
					}
				}
			}
		}
	})
	for _, want := range []string{
		"orders/http.server.request.duration", "orders/rpc.client.call.duration", "catalog/rpc.server.call.duration",
		"orders/pgxpool.max_connections", "orders/pgxpool.canceled_acquires",
		"catalog/pgxpool.max_connections", "catalog/pgxpool.canceled_acquires",
	} {
		if !seen[want] {
			t.Errorf("missing metric data for %s", want)
		}
	}
}
