package app

import (
	"strings"
	"testing"
	"time"
)

func TestLocalConfig(t *testing.T) {
	for _, key := range []string{"HTTP_ADDR", "ADMIN_ADDR", "LOG_LEVEL", "SERVICE_VERSION", "DB_MAX_CONNS", "CATALOG_TARGET", "CATALOG_TIMEOUT", "REQUEST_TIMEOUT", "STARTUP_TIMEOUT", "SHUTDOWN_TIMEOUT", "TLS_CA_FILE", "TLS_CERT_FILE", "TLS_KEY_FILE", "OTEL_EXPORTER_OTLP_ENDPOINT"} {
		t.Setenv(key, "")
	}
	t.Setenv("APP_ENV", "local")
	t.Setenv("DATABASE_URL", "postgres://demo:SYNTHETIC-CANARY@localhost/orders")
	c, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.http.Addr != "127.0.0.1:8080" || c.catalog.Target != "127.0.0.1:9090" || c.AdminAddr != "127.0.0.1:8082" ||
		c.http.Timeout != 2*time.Second || c.catalog.Timeout != 500*time.Millisecond || c.ShutdownTimeout != 10*time.Second {
		t.Fatal("unexpected development defaults")
	}
	t.Run("service overrides", func(t *testing.T) {
		t.Setenv("HTTP_ADDR", ":8181")
		t.Setenv("REQUEST_TIMEOUT", "850ms")
		t.Setenv("CATALOG_TARGET", "products:9191")
		t.Setenv("CATALOG_TIMEOUT", "700ms")
		c, err := loadConfig()
		if err != nil || c.http.Addr != ":8181" || c.http.Timeout != 850*time.Millisecond ||
			c.catalog.Target != "products:9191" || c.catalog.Timeout != 700*time.Millisecond {
			t.Fatalf("unexpected service configuration: %v", err)
		}
		t.Setenv("REQUEST_TIMEOUT", "700ms")
		if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "CATALOG_TIMEOUT") {
			t.Fatal("accepted a catalog call that exhausts the custom request budget")
		}
	})
	for _, tc := range []struct{ name, key, value string }{
		{"no-profile", "APP_ENV", ""},
		{"unknown-profile", "APP_ENV", "staging"},
		{"no-product-auth", "APP_ENV", "production"},
		{"missing-dsn", "DATABASE_URL", " "},
		{"negative-pool", "DB_MAX_CONNS", "-1"},
		{"pool-overflow", "DB_MAX_CONNS", "4294967297"},
		{"unknown-log-level", "LOG_LEVEL", "SYNTHETIC-CANARY"},
		{"malformed-address", "HTTP_ADDR", "127.0.0.1:65536"},
		{"malformed-admin", "ADMIN_ADDR", "not-an-address"},
		{"target-without-host", "CATALOG_TARGET", ":8080"},
		{"target-with-userinfo", "CATALOG_TARGET", "SYNTHETIC-CANARY@catalog:8080"},
		{"target-with-scheme", "CATALOG_TARGET", "dns:///catalog:8080"},
		{"exhausts-request", "CATALOG_TIMEOUT", "2s"},
		{"invalid-budget", "REQUEST_TIMEOUT", "0s"},
		{"invalid-startup", "STARTUP_TIMEOUT", "-10s"},
		{"invalid-shutdown", "SHUTDOWN_TIMEOUT", "1h"},
		{"incomplete-tls", "TLS_KEY_FILE", "SYNTHETIC-CANARY"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.key, tc.value)
			_, err := loadConfig()
			if err == nil || strings.Contains(err.Error(), "SYNTHETIC-CANARY") {
				t.Fatal("configuration must fail without exposing its contents")
			}
		})
	}
}
