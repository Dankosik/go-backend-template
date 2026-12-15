package observe_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"example.com/shop/internal/platform/logging"
	"example.com/shop/internal/platform/observe"
	"go.opentelemetry.io/contrib/instrumentation/google.golang.org/grpc/otelgrpc"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	collectormetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	tracepb "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/protobuf/proto"
)

const canary = "synthetic-private-value"

func TestRejectedStartup(t *testing.T) {
	for _, endpoint := range []string{"localhost:4318", "ftp://localhost", "http://", "http://u:" + canary + "@localhost", "https://localhost/?token=" + canary, "https://localhost/#" + canary} {
		stop, err := observe.Start(t.Context(), "orders", "v1", endpoint)
		if stop != nil || err == nil || strings.Contains(err.Error(), canary) {
			t.Fatal("invalid endpoint did not produce safe startup failure")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	stop, err := observe.Start(ctx, "orders", "v1", "")
	if stop != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("started after cancellation")
	}
}

func TestExportDisabled(t *testing.T) {
	calls := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		select {
		case calls <- struct{}{}:
		default:
		}
	}))
	defer srv.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", srv.URL)
	stop, err := observe.Start(t.Context(), "orders", "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, span := otel.Tracer("orders").Start(t.Context(), "request")
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	remote := trace.SpanContextFromContext(otel.GetTextMapPropagator().Extract(t.Context(), carrier))
	if !remote.IsRemote() || !remote.IsValid() || remote.TraceID() != span.SpanContext().TraceID() {
		t.Fatal("missing propagated trace context")
	}
	span.End()
	if err := stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-calls:
		t.Fatal("exported with empty endpoint")
	default:
	}
}

func TestTransportTelemetry(t *testing.T) {
	clearCollectorSettings(t)
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "untrusted.marker="+canary)

	traces, metrics := make(chan []byte, 4), make(chan []byte, 4)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		if bytes.Contains(b, []byte(canary)) {
			t.Error("private value in OTLP payload")
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		switch r.URL.Path {
		case "/collector/v1/traces":
			traces <- b
		case "/collector/v1/metrics":
			metrics <- b
		default:
			t.Error("unexpected OTLP path")
			w.WriteHeader(404)
		}
	}))
	defer receiver.Close()
	stop, err := observe.Start(t.Context(), "shop-test", "test-version", receiver.URL+"/collector")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if stop != nil {
			_ = stop(context.Background())
		}
	}()
	counter, err := otel.Meter("shop-test").Int64Counter("test.operations")
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"first", canary} {
		counter.Add(t.Context(), 1, metric.WithAttributes(attribute.String("private", value)))
	}
	server := grpc.NewServer(grpc.StatsHandler(otelgrpc.NewServerHandler()))
	healthpb.RegisterHealthServer(server, health.NewServer())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	defer func() {
		server.Stop()
		if err := <-served; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Errorf("RPC listener: %v", err)
		}
	}()
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithStatsHandler(otelgrpc.NewClientHandler()))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	var httpSpan trace.SpanContext
	handler := otelhttp.NewHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpSpan = trace.SpanContextFromContext(r.Context())
		labeler, _ := otelhttp.LabelerFromContext(r.Context())
		labeler.Add(attribute.String("request_id", canary))
		ctx, work := otel.Tracer("orders").Start(r.Context(), canary)
		work.AddEvent(canary)
		work.SetStatus(codes.Error, canary)
		work.SetAttributes(attribute.String("test", canary))
		defer work.End()
		_, err := healthpb.NewHealthClient(conn).Check(ctx, &healthpb.HealthCheckRequest{})
		if err != nil {
			t.Errorf("health check: %v", err)
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}), "orders")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, "POST", "http://example.test/"+canary+"?token="+canary, nil)
	req.Header.Set("Traceparent", "00-00112233445566778899aabbccddeeff-0011223344556677-01")
	req.Header.Set("Tracestate", "test="+canary)
	req.Header.Set("User-Agent", canary)
	handler.ServeHTTP(httptest.NewRecorder(), req)
	server.GracefulStop()
	if err := stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	stop = nil
	var ts collectortrace.ExportTraceServiceRequest
	select {
	case b := <-traces:
		if err := proto.Unmarshal(b, &ts); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("no trace export")
	}
	byParent := map[string]*tracepb.Span{}
	for _, rs := range ts.ResourceSpans {
		fields := map[string]string{}
		for _, a := range rs.Resource.Attributes {
			fields[a.Key] = a.Value.GetStringValue()
		}
		if len(fields) != 2 || fields["service.name"] != "shop-test" || fields["service.version"] != "test-version" {
			t.Fatal("unexpected trace resource identity")
		}
		for _, ss := range rs.ScopeSpans {
			for _, s := range ss.Spans {
				if hex.EncodeToString(s.TraceId) != "00112233445566778899aabbccddeeff" {
					t.Fatal("trace fragmented across transports")
				}
				byParent[hex.EncodeToString(s.ParentSpanId)] = s
			}
		}
	}
	httpServer := byParent["0011223344556677"]
	work := byParent[httpSpan.SpanID().String()]
	if work.GetKind() != tracepb.Span_SPAN_KIND_INTERNAL || work.GetStatus().GetCode() != tracepb.Status_STATUS_CODE_ERROR {
		t.Fatal("missing failed internal span")
	}
	grpcClient := byParent[hex.EncodeToString(work.GetSpanId())]
	grpcServer := byParent[hex.EncodeToString(grpcClient.GetSpanId())]
	if httpServer.GetKind() != tracepb.Span_SPAN_KIND_SERVER || hex.EncodeToString(httpServer.GetSpanId()) != httpSpan.SpanID().String() || grpcClient.GetKind() != tracepb.Span_SPAN_KIND_CLIENT || grpcServer.GetKind() != tracepb.Span_SPAN_KIND_SERVER {
		t.Fatal("wanted linked incoming HTTP, outgoing RPC, incoming RPC spans")
	}
	var ms collectormetrics.ExportMetricsServiceRequest
	select {
	case b := <-metrics:
		if err := proto.Unmarshal(b, &ms); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatal("no metric export")
	}
	counts := map[string]uint64{}
	var sawCounter bool
	for _, rm := range ms.ResourceMetrics {
		fields := map[string]string{}
		for _, a := range rm.Resource.Attributes {
			fields[a.Key] = a.Value.GetStringValue()
		}
		if len(fields) != 2 || fields["service.name"] != "shop-test" || fields["service.version"] != "test-version" {
			t.Fatal("missing metric resource identity")
		}
		for _, sm := range rm.ScopeMetrics {
			for _, m := range sm.Metrics {
				if m.Name == "test.operations" {
					points := m.GetSum().GetDataPoints()
					if len(points) != 1 || len(points[0].Attributes) != 0 || points[0].GetAsInt() != 2 {
						t.Fatal("expected a single unlabelled total for an unknown instrument")
					}
					sawCounter = true
				}
				for _, p := range m.GetHistogram().GetDataPoints() {
					for _, a := range p.Attributes {
						switch {
						case a.Key == "http.response.status_code" && a.Value.GetIntValue() == 503, a.Key == "rpc.status_code" && a.Value.GetStringValue() == "OK":
							counts[m.Name] += p.Count
						default:
							t.Errorf("unexpected metric dimension %q", a.Key)
						}
					}
				}
			}
		}
	}
	if !sawCounter {
		t.Fatal("missing test.operations metric")
	}
	for _, name := range []string{"http.server.request.duration", "rpc.client.call.duration", "rpc.server.call.duration"} {
		if counts[name] != 1 {
			t.Errorf("%s: wanted one observation with its transport outcome; got %d", name, counts[name])
		}
	}
}

func TestCanceledShutdownStopsExportWorkers(t *testing.T) {
	clearCollectorSettings(t)
	synctest.Test(t, func(t *testing.T) {
		stop, err := observe.Start(t.Context(), "orders", "v1", "http://127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := stop(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("stop returned %v, want cancellation", err)
		}
	})
}

func TestShutdownDeadline(t *testing.T) {
	clearCollectorSettings(t)
	entered, release := make(chan struct{}), make(chan struct{})
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer receiver.Close()
	defer close(release)
	stop, err := observe.Start(t.Context(), "orders", "v1", receiver.URL)
	if err != nil {
		t.Fatal(err)
	}
	counter, err := otel.Meter("orders").Int64Counter("requests")
	if err != nil {
		t.Fatal(err)
	}
	counter.Add(t.Context(), 1)
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- stop(ctx) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("final metric export did not reach receiver")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("stop returned %v", err)
		}
	case <-time.After(1500 * time.Millisecond):
		t.Fatal("shutdown outlived caller deadline")
	}
}

func TestFlushStep(t *testing.T) {
	var out bytes.Buffer
	defer log.SetOutput(log.Writer())
	defer log.SetFlags(log.Flags())
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(logging.Logger(&out, "test", "v1", slog.LevelWarn))
	for _, failure := range []error{nil, errors.New(canary)} {
		calls := 0
		step := observe.FlushStep(func(ctx context.Context) error {
			calls++
			if ctx != t.Context() {
				t.Error("flush lost its shutdown budget")
			}
			return failure
		})
		if step.Name != "telemetry" || step.Run(t.Context()) != nil || calls != 1 {
			t.Fatal("expected one best-effort telemetry flush")
		}
		if strings.Contains(out.String(), canary) || strings.Contains(out.String(), "telemetry flush failed") != (failure != nil) {
			t.Fatalf("unexpected flush diagnostic %s", &out)
		}
	}
}

func TestCollectorFailureRedactsDiagnostics(t *testing.T) {
	clearCollectorSettings(t)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, canary, http.StatusBadRequest) }))
	defer receiver.Close()
	var out bytes.Buffer
	previous := slog.Default()
	defer log.SetOutput(log.Writer())
	defer log.SetFlags(log.Flags())
	slog.SetDefault(logging.Logger(&out, "test", "v1", slog.LevelInfo))
	defer slog.SetDefault(previous)
	stop, err := observe.Start(t.Context(), "test", "v1", receiver.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, span := otel.Tracer("test").Start(t.Context(), "work")
	span.End()
	counter, err := otel.Meter("test").Int64Counter("requests")
	if err != nil {
		t.Fatal(err)
	}
	counter.Add(t.Context(), 1)
	err = stop(t.Context())
	if err == nil || strings.Contains(err.Error(), canary) {
		t.Fatal("expected safe final metric export failure")
	}
	if !strings.Contains(out.String(), "telemetry SDK operation failed") || strings.Contains(out.String(), canary) {
		t.Fatal("expected safe asynchronous trace export diagnostic")
	}
}
