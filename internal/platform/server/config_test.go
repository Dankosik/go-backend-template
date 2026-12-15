package server_test

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/server"
)

func TestLoadWithoutDatabase(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("DB_MAX_CONNS", "invalid")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://invalid-in-production")
	t.Setenv("APP_ENV", "production")
	for _, key := range []string{"SERVICE_VERSION", "LOG_LEVEL", "ADMIN_ADDR", "STARTUP_TIMEOUT", "SHUTDOWN_TIMEOUT"} {
		t.Setenv(key, "")
	}
	got, err := server.Load(":8081")
	if err != nil || got.Local || got.Version != "dev" || got.Level != slog.LevelInfo || got.AdminAddr != ":8081" ||
		got.StartupTimeout != 5*time.Second || got.ShutdownTimeout != 10*time.Second {
		t.Fatal("expected process defaults without PostgreSQL settings")
	}

	t.Setenv("APP_ENV", "local")
	t.Setenv("SERVICE_VERSION", "v1.1")
	t.Setenv("LOG_LEVEL", "WaRn")
	t.Setenv("ADMIN_ADDR", "[::1]:65535")
	t.Setenv("STARTUP_TIMEOUT", "1ns")
	t.Setenv("SHUTDOWN_TIMEOUT", "5m")
	got, err = server.Load(":8081")
	if err != nil || !got.Local || got.Version != "v1.1" || got.Level != slog.LevelWarn || got.AdminAddr != "[::1]:65535" ||
		got.StartupTimeout != time.Nanosecond || got.ShutdownTimeout != 5*time.Minute {
		t.Fatal("expected fresh process settings including both timeout boundaries")
	}
}

func TestLoadReportsFirstInvalidSetting(t *testing.T) {
	const secret = "SYNTHETIC-CANARY"
	t.Setenv("SERVICE_VERSION", "v1.1")
	keys := []string{"APP_ENV", "LOG_LEVEL", "ADMIN_ADDR", "STARTUP_TIMEOUT", "SHUTDOWN_TIMEOUT"}
	for _, key := range keys {
		t.Setenv(key, secret)
	}
	// Fix one setting at a time, leaving all subsequent inputs malformed.
	for _, key := range keys {
		got, err := server.Load(":8081")
		if err == nil || !strings.Contains(err.Error(), key) || strings.Contains(err.Error(), secret) {
			t.Errorf("expected a safe %s error", key)
		}
		if got.Version != "v1.1" {
			t.Errorf("lost version for startup log on %s failure", key)
		}
		if key == "APP_ENV" {
			t.Setenv(key, "local")
		} else {
			t.Setenv(key, "")
		}
	}
	for _, key := range []string{"STARTUP_TIMEOUT", "SHUTDOWN_TIMEOUT"} {
		for _, raw := range []string{"1", "0s", "-1ns", "5m1ns"} {
			t.Setenv(key, raw)
			if _, err := server.Load(":8081"); err == nil || !strings.Contains(err.Error(), key) {
				t.Errorf("expected rejection of %s=%q", key, raw)
			}
		}
		t.Setenv(key, "")
	}
}

func TestCollectorEndpoint(t *testing.T) {
	const key = "OTEL_EXPORTER_OTLP_ENDPOINT"
	for _, tc := range []struct {
		local bool
		url   string
	}{
		{false, ""}, {true, "http://localhost:4318"}, {false, "https://collector.example:4318"},
	} {
		t.Setenv(key, tc.url)
		if got, err := server.CollectorEndpoint(tc.local); err != nil || got != tc.url {
			t.Errorf("did not preserve endpoint %q for local=%t", tc.url, tc.local)
		}
	}
	t.Setenv(key, "http://SYNTHETIC-CANARY@collector.example")
	if got, err := server.CollectorEndpoint(false); got != "" || err == nil || !strings.Contains(err.Error(), "HTTPS") || strings.Contains(err.Error(), "SYNTHETIC-CANARY") {
		t.Fatal("production must reject plaintext OTLP without returning or exposing the endpoint")
	}
}
