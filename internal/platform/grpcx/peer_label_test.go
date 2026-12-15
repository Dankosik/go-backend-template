package grpcx_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/grpcx"
	"example.com/shop/internal/platform/logtest"
	"example.com/shop/internal/platform/server"
)

func TestPeerCloseDiagnostics(t *testing.T) {
	var logs bytes.Buffer
	logtest.SetDefault(t, slog.New(slog.NewTextHandler(&logs, nil)))
	clearCredentials(t)
	t.Setenv("CATALOG_TARGET", "private.invalid:9090")
	t.Setenv("CATALOG_TIMEOUT", "100ms")
	client, err := grpcx.LoadClient(true, "CATALOG", "", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	abort := errors.New("stop")
	cfg := bootstrap.Config{Settings: server.Settings{StartupTimeout: time.Second, ShutdownTimeout: time.Second}}
	err = bootstrap.Run(t.Context(), cfg, func(_ context.Context, a *bootstrap.App) (bootstrap.API, error) {
		conn, err := client.Connect(a)
		if err != nil {
			return bootstrap.API{}, err
		}
		if err = conn.Close(); err != nil {
			return bootstrap.API{}, err
		}
		return bootstrap.API{}, abort
	})
	if !errors.Is(err, abort) || !strings.Contains(logs.String(), "catalog client close failed") || strings.Contains(logs.String(), "private.invalid") {
		t.Fatal("missing or unsafe peer label", logs.String())
	}
}
