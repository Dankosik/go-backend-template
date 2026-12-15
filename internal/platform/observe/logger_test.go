package observe_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/observe"
	"go.opentelemetry.io/otel/trace"
)

const canary = "synthetic-private-value"

func TestLoggerNumericBounds(t *testing.T) {
	for _, tc := range []struct {
		status                   int
		duration                 time.Duration
		wantStatus, wantDuration string
	}{
		{99, -time.Nanosecond, "", ""},
		{100, 0, "100", "0"},
		{599, -time.Nanosecond, "599", ""},
		{600, 0, "", "0"},
	} {
		var out bytes.Buffer
		log := observe.Logger(&out, "orders", "v1", slog.LevelInfo)
		log.With("duration", tc.duration).Info("request ended", "status", tc.status)
		var record map[string]json.RawMessage
		if err := json.Unmarshal(out.Bytes(), &record); err != nil {
			t.Fatal(err)
		}
		if string(record["status"]) != tc.wantStatus || string(record["duration"]) != tc.wantDuration {
			t.Errorf("status %d, duration %s: got %s", tc.status, tc.duration, &out)
		}
	}
}

func TestLogger(t *testing.T) {
	var out bytes.Buffer
	log := observe.Logger(&out, "orders", "v1", slog.LevelWarn)
	log.Info("below threshold")
	if out.Len() != 0 {
		t.Fatal("logger wrote below threshold")
	}
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}})
	ctx := trace.ContextWithSpanContext(t.Context(), sc)
	err := errors.Join(fmt.Errorf("connect: %w", errors.New(canary)), errors.New("failed"))
	derived := log.With("err", err, "duration", time.Second, "service", canary, "trace_id", canary)
	derived.WarnContext(ctx, "request ended", "status", 503, "msg", canary, "span_id", canary, "duration", err, slog.Group(canary, slog.String("status", canary)))
	derived.WithGroup(canary).With("status", 500).WarnContext(ctx, "grouped", "status", 503, "token", canary)
	log.Warn("no active span")
	if strings.Contains(out.String(), canary) {
		t.Fatal("private value present in JSON")
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d records, want 3", len(lines))
	}
	for i, line := range lines {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatal(err)
		}
		if record["service"] != "orders" || record["version"] != "v1" || record["level"] != "WARN" {
			t.Fatalf("record %d: missing metadata", i)
		}
		if i < 2 && (record["trace_id"] != sc.TraceID().String() || record["span_id"] != sc.SpanID().String() || record["duration"] != float64(time.Second)) {
			t.Errorf("record %d: missing trace correlation or duration", i)
		}
		if i == 0 && (record["msg"] != "request ended" || record["status"] != float64(503)) {
			t.Error("event or status lost")
		}
		if i == 1 && record["status"] != nil {
			t.Error("grouped status escaped its namespace")
		}
		if i == 2 && (record["trace_id"] != nil || record["span_id"] != nil || record["duration"] != nil) {
			t.Error("unrelated record inherited attributes")
		}
	}
}
