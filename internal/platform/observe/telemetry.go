// Package observe configures OpenTelemetry providers for instrumented services.
package observe

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/exemplar"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

const exportTimeout = 2 * time.Second

// Start installs process-wide providers. Call once, before creating transport
// handlers. endpoint is a trusted OTLP/HTTP base URL (empty: correlate spans
// without exporting). Service, version and instrumentation names are trusted
// deployment/code constants, never request data. Call stop once after draining
// handlers, with a fresh context. Expiry can discard buffered telemetry.
func Start(ctx context.Context, service, version, endpoint string) (func(context.Context) error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var base *url.URL
	if endpoint != "" {
		u, err := url.Parse(endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || strings.ContainsAny(endpoint, "?#") {
			return nil, errors.New("telemetry: expected an HTTP(S) collector base URL without credentials, query or fragment")
		}
		base = u
	}
	// An SDK error can include the endpoint or collector response body.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) { slog.Warn("telemetry SDK operation failed") }))
	res := resource.NewSchemaless(attribute.String("service.name", service), attribute.String("service.version", version))
	traceOpts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res), sdktrace.WithRawSpanLimits(sdktrace.SpanLimits{})}
	metricOpts := []sdkmetric.Option{sdkmetric.WithResource(res)}
	var processor sdktrace.SpanProcessor
	if base != nil {
		client := &http.Client{
			Timeout:       exportTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}
		te, err := otlptracehttp.New(ctx,
			otlptracehttp.WithEndpointURL(base.JoinPath("v1/traces").String()),
			otlptracehttp.WithHTTPClient(client),
			otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}),
		)
		if err != nil {
			return nil, errors.New("telemetry: cannot initialize trace exporter")
		}
		me, err := otlpmetrichttp.New(ctx,
			otlpmetrichttp.WithEndpointURL(base.JoinPath("v1/metrics").String()),
			otlpmetrichttp.WithHTTPClient(client),
			otlpmetrichttp.WithRetry(otlpmetrichttp.RetryConfig{Enabled: false}),
		)
		if err != nil {
			_ = te.Shutdown(ctx)
			return nil, errors.New("telemetry: cannot initialize metric exporter")
		}
		processor = sdktrace.NewBatchSpanProcessor(summaryExporter{te, res}, sdktrace.WithExportTimeout(exportTimeout))
		traceOpts = append(traceOpts, sdktrace.WithSpanProcessor(processor))
		// HTTP and RPC duration histograms supply counts and latency by outcome.
		// Exemplars can retain even attributes dropped by a view.
		view := sdkmetric.NewView(sdkmetric.Instrument{Name: "*"}, sdkmetric.Stream{AttributeFilter: outcomeLabel})
		metricOpts = append(metricOpts,
			sdkmetric.WithView(view), sdkmetric.WithExemplarFilter(exemplar.AlwaysOffFilter),
			sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metricExporter{me, res}, sdkmetric.WithTimeout(exportTimeout))),
		)
	}
	tp := sdktrace.NewTracerProvider(traceOpts...)
	mp := sdkmetric.NewMeterProvider(metricOpts...)
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	return func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		terr := tp.Shutdown(ctx)
		if terr != nil && processor != nil {
			// With an already expired context the SDK can retire the provider
			// before notifying its processor. Signal its idempotent shutdown too.
			_ = processor.Shutdown(ctx)
		}
		merr := mp.Shutdown(ctx)
		if err := ctx.Err(); err != nil {
			return err
		}
		if terr != nil || merr != nil {
			return errors.New("telemetry: exporter shutdown failed")
		}
		return nil
	}, nil
}

func outcomeLabel(kv attribute.KeyValue) bool {
	switch kv.Key {
	case "http.response.status_code":
		return kv.Value.Type() == attribute.INT64 && kv.Value.AsInt64() >= 100 && kv.Value.AsInt64() <= 599
	case "rpc.status_code":
		if kv.Value.Type() != attribute.STRING {
			return false
		}
		switch kv.Value.AsString() {
		case "OK", "CANCELLED", "UNKNOWN", "INVALID_ARGUMENT", "DEADLINE_EXCEEDED", "NOT_FOUND", "ALREADY_EXISTS", "PERMISSION_DENIED", "RESOURCE_EXHAUSTED", "FAILED_PRECONDITION", "ABORTED", "OUT_OF_RANGE", "UNIMPLEMENTED", "INTERNAL", "UNAVAILABLE", "DATA_LOSS", "UNAUTHENTICATED":
			return true
		}
	}
	return false
}

// Both SDK providers merge OTEL_RESOURCE_ATTRIBUTES into WithResource.
// Only export the explicit service identity, without mutating SDK-owned data.
type metricExporter struct {
	sdkmetric.Exporter
	identity *resource.Resource
}

func (e metricExporter) Export(ctx context.Context, data *metricdata.ResourceMetrics) error {
	out := *data
	out.Resource = e.identity
	return e.Exporter.Export(ctx, &out)
}

// Transport instrumentation can put raw URLs, unknown methods and error text
// into spans. Export topology, timing and outcome, not arbitrary request data.
// RawSpanLimits above disables attributes, links and events at collection.
type summaryExporter struct {
	sdktrace.SpanExporter
	identity *resource.Resource
}

func (e summaryExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	summaries := make([]sdktrace.ReadOnlySpan, len(spans))
	for i, s := range spans {
		summaries[i] = spanSummary{s, e.identity}
	}
	return e.SpanExporter.ExportSpans(ctx, summaries)
}

type spanSummary struct {
	sdktrace.ReadOnlySpan
	identity *resource.Resource
}

func (s spanSummary) Resource() *resource.Resource { return s.identity }

func (s spanSummary) Name() string { return s.SpanKind().String() }
func (s spanSummary) Status() sdktrace.Status {
	return sdktrace.Status{Code: s.ReadOnlySpan.Status().Code}
}
func (s spanSummary) SpanContext() trace.SpanContext {
	return s.ReadOnlySpan.SpanContext().WithTraceState(trace.TraceState{})
}
