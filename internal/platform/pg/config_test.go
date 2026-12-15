package pg_test

import (
	"os"
	"strings"
	"testing"

	"example.com/shop/internal/platform/pg"
)

func TestLoadSettings(t *testing.T) {
	const dsn = "postgres://demo:SYNTHETIC-CANARY@localhost/shop"
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("DB_MAX_CONNS", "")
	if err := os.Unsetenv("DB_MAX_CONNS"); err != nil {
		t.Fatal(err)
	}
	if s, err := pg.LoadSettings(); err != nil || s.MaxConns != 10 {
		t.Fatal("unset DB_MAX_CONNS must default to 10")
	}
	for _, tc := range []struct {
		raw  string
		want int32
	}{
		{"", 10},
		{"1", 1},
		{"0012", 12},
		{"1024", 1024},
	} {
		t.Setenv("DB_MAX_CONNS", tc.raw)
		s, err := pg.LoadSettings()
		if err != nil || s.DatabaseURL != dsn || s.MaxConns != tc.want {
			t.Errorf("DB_MAX_CONNS=%q: expected unchanged DSN and limit %d", tc.raw, tc.want)
		}
	}
}

func TestLoadSettingsRejectsInvalidInput(t *testing.T) {
	t.Setenv("DB_MAX_CONNS", "1")
	for _, blank := range []string{"", " \t"} {
		t.Setenv("DATABASE_URL", blank)
		if _, err := pg.LoadSettings(); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
			t.Error("expected required DATABASE_URL error")
		}
	}
	t.Setenv("DATABASE_URL", "postgres://demo:SYNTHETIC-CANARY@localhost/shop")
	for _, raw := range []string{"0", "-1", "1025", "4294967297", "0x10", "SYNTHETIC-CANARY"} {
		t.Setenv("DB_MAX_CONNS", raw)
		_, err := pg.LoadSettings()
		if err == nil || !strings.Contains(err.Error(), "DB_MAX_CONNS") || strings.Contains(err.Error(), "SYNTHETIC-CANARY") {
			t.Errorf("expected safe DB_MAX_CONNS error for %q", raw)
		}
	}
}
