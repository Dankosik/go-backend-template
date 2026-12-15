package app

import (
	"strings"
	"testing"
)

func TestOrdersProductionRefusals(t *testing.T) {
	for _, k := range []string{"LOG_LEVEL", "ADMIN_ADDR", "STARTUP_TIMEOUT", "SHUTDOWN_TIMEOUT", "DATABASE_URL", "DB_MAX_CONNS"} {
		t.Setenv(k, "")
	}
	t.Setenv("APP_ENV", "production")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://SYNTHETIC-CANARY@collector.example")
	t.Setenv("HTTP_ADDR", "SYNTHETIC-CANARY")
	check := func(want string) {
		t.Helper()
		if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "SYNTHETIC-CANARY") {
			t.Fatalf("expected safe %s error", want)
		}
	}
	check("DATABASE_URL")
	t.Setenv("DATABASE_URL", "postgres://demo:SYNTHETIC-CANARY@localhost/orders")
	check("HTTPS")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "https://collector.example")
	check("authentication")
}
