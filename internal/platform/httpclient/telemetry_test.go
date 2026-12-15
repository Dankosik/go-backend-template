package httpclient_test

import (
	"bytes"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/shop/internal/platform/httpx"
	"example.com/shop/internal/platform/observe"
	"example.com/shop/internal/platform/server"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"
)

func TestHTTPTransportTelemetry(t *testing.T) {
	const private = "private-request-canary"
	t.Setenv("SERVICE_INSTANCE_ID", "")
	t.Setenv("OTEL_TRACES_SAMPLER", "always_on")
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "OTEL_EXPORTER_OTLP_") {
			t.Setenv(name, "")
		}
	}
	var traces, metrics atomic.Bool
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, err := io.ReadAll(r.Body)
		if err != nil || bytes.Contains(data, []byte(private)) {
			t.Error("unreadable or sensitive telemetry")
		}
		if r.URL.Path == "/v1/traces" && len(data) != 0 {
			traces.Store(true)
		}
		if r.URL.Path == "/v1/metrics" && bytes.Contains(data, []byte("http.client.request.duration")) {
			metrics.Store(true)
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer receiver.Close()
	stop, err := observe.Start(t.Context(), "test", "v1", receiver.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := stop(t.Context()); err != nil || !traces.Load() || !metrics.Load() {
			t.Errorf("traces=%t, client metrics=%t, error=%v", traces.Load(), metrics.Load(), err)
		}
	}()
	ctx, parent := otel.Tracer("test").Start(t.Context(), "parent")
	defer parent.End()
	server := httpx.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		span := trace.SpanContextFromContext(r.Context())
		if !span.IsValid() || span.TraceID() != parent.SpanContext().TraceID() || span.SpanID() == parent.SpanContext().SpanID() {
			t.Error("missing or disconnected HTTP server span")
		}
		w.WriteHeader(http.StatusBadGateway)
	}), "proxy", server.NewAdmission(1), 5*time.Second)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	defer func() {
		server.GracefulStop()
		if err := <-served; !errors.Is(err, http.ErrServerClosed) {
			t.Errorf("listener: %v", err)
		}
	}()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+listener.Addr().String()+"/"+private+"?token="+private, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+private)
	resp, err := clientWithTimeout(t, 5*time.Second).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway || req.Header.Get("Traceparent") != "" {
		t.Fatalf("status=%d, original request modified=%t", resp.StatusCode, req.Header.Get("Traceparent") != "")
	}
}
