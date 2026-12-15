package app

import (
	"strings"
	"testing"
	"time"
)

func TestCatalogTransportPolicy(t *testing.T) {
	for _, k := range []string{"GRPC_ADDR", "RPC_TIMEOUT", "ADMIN_ADDR", "LOG_LEVEL", "DB_MAX_CONNS", "STARTUP_TIMEOUT", "SHUTDOWN_TIMEOUT", "TLS_CA_FILE", "TLS_CERT_FILE", "TLS_KEY_FILE", "OTEL_EXPORTER_OTLP_ENDPOINT"} {
		t.Setenv(k, "")
	}
	t.Setenv("APP_ENV", "local")
	t.Setenv("DATABASE_URL", "postgres://localhost/catalog")
	c, err := loadConfig()
	if err != nil || c.rpc.Addr != "127.0.0.1:9090" || c.AdminAddr != "127.0.0.1:8081" || c.rpc.Timeout != 2*time.Second {
		t.Fatalf("unexpected local configuration: %v", err)
	}
	t.Run("service overrides", func(t *testing.T) {
		t.Setenv("GRPC_ADDR", ":9191")
		t.Setenv("RPC_TIMEOUT", "750ms")
		c, err := loadConfig()
		if err != nil || c.rpc.Addr != ":9191" || c.rpc.Timeout != 750*time.Millisecond {
			t.Fatalf("unexpected RPC configuration: %v", err)
		}
		t.Setenv("RPC_TIMEOUT", "0s")
		if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "RPC_TIMEOUT") {
			t.Fatal("accepted a zero RPC timeout")
		}
	})
	t.Setenv("APP_ENV", "production")
	if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "TLS_CA_FILE") {
		t.Fatal("missing production mTLS must fail")
	}
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://collector.local")
	if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatal("plaintext production telemetry must fail")
	}
}
