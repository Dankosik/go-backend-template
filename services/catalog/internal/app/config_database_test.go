package app

import (
	"strings"
	"testing"
)

func TestCatalogRequiresDatabase(t *testing.T) {
	for _, k := range []string{"LOG_LEVEL", "ADMIN_ADDR", "STARTUP_TIMEOUT", "SHUTDOWN_TIMEOUT", "DATABASE_URL", "DB_MAX_CONNS"} {
		t.Setenv(k, "")
	}
	t.Setenv("APP_ENV", "local")
	if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatal("expected missing DATABASE_URL for local Catalog")
	}
	t.Setenv("DATABASE_URL", "postgres://demo:SYNTHETIC-CANARY@localhost/catalog")
	t.Setenv("DB_MAX_CONNS", "SYNTHETIC-CANARY")
	if _, err := loadConfig(); err == nil || !strings.Contains(err.Error(), "DB_MAX_CONNS") || strings.Contains(err.Error(), "SYNTHETIC-CANARY") {
		t.Fatal("expected safe pool error after setting DATABASE_URL")
	}
}
