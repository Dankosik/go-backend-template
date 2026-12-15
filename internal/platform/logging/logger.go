// Package logging provides structured logs and trace correlation without the
// OpenTelemetry SDK, exporters, database driver or service-specific configuration.
package logging

import (
	"context"
	"io"
	"log/slog"

	"go.opentelemetry.io/otel/trace"
)

// Logger writes JSON records to w. Messages must be static event names; service
// and version are deployment metadata. Only top-level numeric HTTP status and
// duration fields are accepted from callers. IDs come from the active span.
func Logger(w io.Writer, service, version string, level slog.Level) *slog.Logger {
	h := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level}).WithAttrs([]slog.Attr{
		slog.String("service", service), slog.String("version", version),
	})
	return slog.New(logHandler{Handler: h})
}

type logHandler struct {
	slog.Handler
	grouped bool
}

func safeLogAttr(a slog.Attr) bool {
	switch a.Key {
	case "status":
		return a.Value.Kind() == slog.KindInt64 && a.Value.Int64() >= 100 && a.Value.Int64() <= 599
	case "duration":
		return a.Value.Kind() == slog.KindDuration && a.Value.Duration() >= 0
	default:
		return false
	}
}

func (h logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if !h.grouped {
		var allowed []slog.Attr
		for _, a := range attrs {
			if safeLogAttr(a) {
				allowed = append(allowed, a)
			}
		}
		h.Handler = h.Handler.WithAttrs(allowed)
	}
	return h
}

func (h logHandler) WithGroup(name string) slog.Handler {
	h.grouped = h.grouped || name != ""
	return h
}

func (h logHandler) Handle(ctx context.Context, r slog.Record) error {
	clean := slog.NewRecord(r.Time, r.Level, r.Message, r.PC)
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		clean.AddAttrs(slog.String("trace_id", sc.TraceID().String()), slog.String("span_id", sc.SpanID().String()))
	}
	if !h.grouped {
		r.Attrs(func(a slog.Attr) bool {
			if safeLogAttr(a) {
				clean.AddAttrs(a)
			}
			return true
		})
	}
	return h.Handler.Handle(ctx, clean)
}
