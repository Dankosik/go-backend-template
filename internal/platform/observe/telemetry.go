package observe

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"example.com/shop/internal/platform/server"
	"github.com/go-logr/logr"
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

func Start(ctx context.Context, service, version, endpoint string) (func(context.Context) error, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c, err := loadCollector(endpoint)
	if err != nil {
		return nil, err
	}
	attrs := []attribute.KeyValue{attribute.String("service.name", service), attribute.String("service.version", version)}
	if c.instanceID != "" {
		attrs = append(attrs, attribute.String("service.instance.id", c.instanceID))
	}

	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) { slog.Warn("telemetry SDK operation failed") }))
	res := resource.NewSchemaless(attrs...)
	traceOpts := []sdktrace.TracerProviderOption{sdktrace.WithResource(res), sdktrace.WithRawSpanLimits(sdktrace.SpanLimits{})}
	metricOpts := []sdkmetric.Option{sdkmetric.WithResource(res)}
	var abortTraces func(context.Context)
	if c.base != nil {
		otel.SetLogger(logr.Discard())
		te, err := otlptracehttp.New(ctx,
			otlptracehttp.WithEndpointURL(c.base.JoinPath("v1/traces").String()),
			otlptracehttp.WithHTTPClient(c.traces),
			otlptracehttp.WithRetry(otlptracehttp.RetryConfig{Enabled: false}),
		)
		if err != nil {
			return nil, errors.New("telemetry: cannot initialize trace exporter")
		}
		me, err := otlpmetrichttp.New(ctx,
			otlpmetrichttp.WithEndpointURL(c.base.JoinPath("v1/metrics").String()),
			otlpmetrichttp.WithHTTPClient(c.metrics),
			otlpmetrichttp.WithRetry(otlpmetrichttp.RetryConfig{Enabled: false}),
		)
		if err != nil {
			_ = te.Shutdown(ctx)
			return nil, errors.New("telemetry: cannot initialize metric exporter")
		}
		processor := sdktrace.NewBatchSpanProcessor(summaryExporter{te, res}, sdktrace.WithExportTimeout(c.traces.Timeout))
		abortTraces = func(ctx context.Context) {
			_ = te.Shutdown(ctx)
			_ = processor.Shutdown(ctx)
		}
		traceOpts = append(traceOpts, sdktrace.WithSpanProcessor(processor))

		view := sdkmetric.NewView(sdkmetric.Instrument{Name: "*"}, sdkmetric.Stream{AttributeFilter: outcomeLabel})
		metricOpts = append(metricOpts,
			sdkmetric.WithView(view), sdkmetric.WithExemplarFilter(exemplar.AlwaysOffFilter),
			sdkmetric.WithReader(sdkmetric.NewPeriodicReader(metricExporter{me, res}, sdkmetric.WithTimeout(c.metrics.Timeout))),
		)
	}
	tp := sdktrace.NewTracerProvider(traceOpts...)
	mp := sdkmetric.NewMeterProvider(metricOpts...)
	shutdown := func(ctx context.Context) error {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		terr := tp.Shutdown(ctx)
		if terr != nil && abortTraces != nil {
			abortTraces(ctx)
		}
		merr := mp.Shutdown(ctx)
		if c.base != nil {
			c.traces.CloseIdleConnections()
			c.metrics.CloseIdleConnections()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if terr != nil || merr != nil {
			return errors.New("telemetry: exporter shutdown failed")
		}
		return nil
	}
	if c.base != nil {
		if err := registerRuntimeMetrics(mp.Meter("example.com/shop/internal/platform/observe")); err != nil {
			_ = shutdown(ctx)
			return nil, errors.New("telemetry: cannot initialize runtime metrics")
		}
	}
	otel.SetTracerProvider(tp)
	otel.SetMeterProvider(mp)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	return shutdown, nil
}

func FlushStep(flush func(context.Context) error) server.Step {
	return server.Step{Name: "telemetry", Run: func(ctx context.Context) error {
		if flush(ctx) != nil {
			slog.Warn("telemetry flush failed")
		}
		return nil
	}}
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

type metricExporter struct {
	sdkmetric.Exporter
	identity *resource.Resource
}

func (e metricExporter) Export(ctx context.Context, data *metricdata.ResourceMetrics) error {
	out := *data
	out.Resource = e.identity
	return e.Exporter.Export(ctx, &out)
}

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
