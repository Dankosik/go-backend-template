package observe_test

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/shop/internal/platform/observe"
	"github.com/go-logr/logr"
	"go.opentelemetry.io/otel"
	collectormetrics "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortrace "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	resourcepb "go.opentelemetry.io/proto/otlp/resource/v1"
	"google.golang.org/protobuf/proto"
)

func exportToCollector(t *testing.T, endpoint string) error {
	t.Helper()
	stop, err := observe.Start(t.Context(), "orders", "v1", endpoint)
	if err != nil {
		t.Fatal(err)
	}
	_, span := otel.Tracer("orders").Start(t.Context(), "request")
	span.End()
	counter, err := otel.Meter("orders").Int64Counter("requests")
	if err != nil {
		_ = stop(t.Context())
		t.Fatal(err)
	}
	counter.Add(t.Context(), 1)
	return stop(t.Context())
}

func TestCollectorMutualTLSAndIdentity(t *testing.T) {
	clearCollectorSettings(t)
	id := strings.Repeat("aZ0.-_", 21) + "19"
	t.Setenv("SERVICE_INSTANCE_ID", id)
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "service.instance.id="+collectorSecret+",untrusted="+collectorSecret)
	clients := x509.NewCertPool()
	traceCert, traceKey := collectorClient(t, "traces", clients)
	metricCert, metricKey := collectorClient(t, "metrics", clients)
	t.Setenv(otlpPrefix+"CLIENT_CERTIFICATE", metricCert)
	t.Setenv(otlpPrefix+"CLIENT_KEY", traceKey)
	t.Setenv(otlpPrefix+"TRACES_CLIENT_CERTIFICATE", traceCert)
	t.Setenv(otlpPrefix+"METRICS_CLIENT_KEY", metricKey)
	var traces, metrics atomic.Int32
	receiver := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-protobuf")
		b, err := io.ReadAll(r.Body)
		if err != nil || bytes.Contains(b, []byte(collectorSecret)) {
			t.Error("unreadable or unsafe payload")
			return
		}
		peer := r.TLS.PeerCertificates[0].Subject.CommonName
		var resource *resourcepb.Resource
		switch r.URL.Path {
		case "/v1/traces":
			traces.Add(1)
			var data collectortrace.ExportTraceServiceRequest
			if peer != "traces" || proto.Unmarshal(b, &data) != nil || len(data.ResourceSpans) != 1 {
				t.Error("wrong trace certificate or payload")
				return
			}
			resource = data.ResourceSpans[0].Resource
		case "/v1/metrics":
			metrics.Add(1)
			var data collectormetrics.ExportMetricsServiceRequest
			if peer != "metrics" || proto.Unmarshal(b, &data) != nil || len(data.ResourceMetrics) != 1 {
				t.Error("wrong metric certificate or payload")
				return
			}
			resource = data.ResourceMetrics[0].Resource
		default:
			t.Error("unexpected OTLP path")
			return
		}
		got := make(map[string]string)
		for _, field := range resource.GetAttributes() {
			got[field.Key] = field.Value.GetStringValue()
		}
		want := map[string]string{"service.name": "orders", "service.version": "v1", "service.instance.id": id}
		if len(resource.GetAttributes()) != len(want) || !maps.Equal(got, want) {
			t.Errorf("%s: unexpected resource identity", r.URL.Path)
		}
	}))
	receiver.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clients}
	receiver.StartTLS()
	defer receiver.Close()
	ca := collectorPEM(t, "CERTIFICATE", receiver.Certificate().Raw)
	t.Setenv(otlpPrefix+"CERTIFICATE", ca+".missing")
	t.Setenv(otlpPrefix+"TRACES_CERTIFICATE", ca)
	t.Setenv(otlpPrefix+"METRICS_CERTIFICATE", ca)
	var logs bytes.Buffer
	otel.SetLogger(logr.FromSlogHandler(slog.NewTextHandler(&logs, nil)))
	defer otel.SetLogger(logr.Discard())
	if err := exportToCollector(t, receiver.URL); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logs.String(), collectorSecret) {
		t.Fatal("SDK exposed an overridden certificate path")
	}
	t.Setenv(otlpPrefix+"CERTIFICATE", ca)
	t.Setenv(otlpPrefix+"TRACES_CERTIFICATE", "")
	if traces.Load() != 1 || metrics.Load() != 1 {
		t.Fatal("expected one authenticated export per signal")
	}
	t.Setenv(otlpPrefix+"METRICS_CERTIFICATE", traceCert)
	if err := exportToCollector(t, receiver.URL); err == nil || metrics.Load() != 1 || traces.Load() != 2 {
		t.Fatal("wrong metric trust root must block only metrics")
	}
	t.Setenv(otlpPrefix+"METRICS_CERTIFICATE", "")
	t.Setenv(otlpPrefix+"TRACES_CERTIFICATE", metricCert)
	if err := exportToCollector(t, receiver.URL); metrics.Load() != 2 || traces.Load() != 2 {
		t.Fatalf("wrong trace trust root must block only traces, shutdown returned %v", err)
	}
}

func TestCollectorMutualTLSProxy(t *testing.T) {
	clearCollectorSettings(t)
	clients := x509.NewCertPool()
	cert, key := collectorClient(t, "collector", clients)
	t.Setenv(otlpPrefix+"CLIENT_CERTIFICATE", cert)
	t.Setenv(otlpPrefix+"CLIENT_KEY", key)
	var connects, tlsDials atomic.Int32
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil {
			t.Error("proxy authenticated the collector client")
		}
		if r.Method == http.MethodConnect {
			connects.Add(1)
		}
		w.WriteHeader(http.StatusBadGateway)
	})
	plain := httptest.NewServer(handler)
	defer plain.Close()
	secure := httptest.NewUnstartedServer(handler)
	secure.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			tlsDials.Add(1)
		}
	}
	secure.TLS = &tls.Config{ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: clients}
	secure.StartTLS()
	defer secure.Close()
	t.Setenv(otlpPrefix+"CERTIFICATE", collectorPEM(t, "CERTIFICATE", secure.Certificate().Raw))
	original := http.DefaultTransport
	defer func() { http.DefaultTransport = original }()
	for _, proxy := range []string{plain.URL, secure.URL} {
		u, err := url.Parse(proxy)
		if err != nil {
			t.Fatal(err)
		}
		http.DefaultTransport = &http.Transport{Proxy: http.ProxyURL(u)}
		if err := exportToCollector(t, "https://collector.invalid"); err == nil {
			t.Fatal("expected a failed export")
		}
	}
	if connects.Load() != 2 || tlsDials.Load() != 0 {
		t.Fatalf("wanted two HTTP CONNECT requests and no HTTPS proxy dials, got %d and %d", connects.Load(), tlsDials.Load())
	}
}

func TestCollectorSingleAttempt(t *testing.T) {
	clearCollectorSettings(t)
	for _, status := range []int{http.StatusFound, http.StatusTemporaryRedirect, http.StatusPermanentRedirect, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var traces, metrics atomic.Int32
			receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/traces":
					traces.Add(1)
				case "/v1/metrics":
					metrics.Add(1)
				default:
					t.Error("exporter followed a redirect")
					return
				}
				w.Header().Set("Location", "/redirect")
				w.WriteHeader(status)
			}))
			defer receiver.Close()
			if err := exportToCollector(t, receiver.URL); err == nil || traces.Load() != 1 || metrics.Load() != 1 {
				t.Fatalf("wanted one failed attempt per signal, got %d traces, %d metrics, %v", traces.Load(), metrics.Load(), err)
			}
		})
	}
}

func TestCollectorSignalTimeouts(t *testing.T) {
	clearCollectorSettings(t)
	t.Setenv(otlpPrefix+"TIMEOUT", "300000")
	t.Setenv(otlpPrefix+"TRACES_TIMEOUT", "250")
	t.Setenv(otlpPrefix+"METRICS_TIMEOUT", "700")
	var traces, metrics atomic.Int64
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
			return
		}
		select {
		case <-r.Context().Done():
		case <-time.After(1500 * time.Millisecond):
			t.Errorf("%s: export outlived its signal timeout", r.URL.Path)
		}
		switch r.URL.Path {
		case "/v1/traces":
			traces.Store(time.Since(start).Milliseconds())
		case "/v1/metrics":
			metrics.Store(time.Since(start).Milliseconds())
		}
	}))
	defer func() {
		receiver.Close()
		if traces.Load() < 100 || traces.Load() > 600 || metrics.Load() < 500 {
			t.Errorf("expected independent request cancellations, got traces %d ms, metrics %d ms", traces.Load(), metrics.Load())
		}
	}()
	if err := exportToCollector(t, receiver.URL); err == nil {
		t.Fatal("expected a metric export timeout")
	}
}

func TestTraceExportStopsAtShutdownDeadline(t *testing.T) {
	clearCollectorSettings(t)
	t.Setenv(otlpPrefix+"TIMEOUT", "300000")
	entered, canceled, release := make(chan struct{}), make(chan struct{}), make(chan struct{})
	receiver := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		close(entered)
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-release:
		}
	}))
	defer receiver.Close()
	defer close(release)
	stop, err := observe.Start(t.Context(), "svc", "v1", receiver.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, span := otel.Tracer("svc").Start(t.Context(), "trace")
	span.End()
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- stop(ctx) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("trace export did not reach the collector")
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("expected caller deadline")
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown outlived caller deadline")
	}
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("trace export continued after shutdown")
	}
}
