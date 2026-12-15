//go:build integration

package app_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/pg"
	"example.com/shop/internal/platform/server"
)

func TestShutdownWithHeldConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	pool, err := pg.Open(ctx, pg.Settings{DatabaseURL: os.Getenv("ORDERS_DATABASE_URL"), MaxConns: 1}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire: %T", err)
	}
	defer conn.Release()

	started := make(chan struct{})
	closed := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		step := pg.CloseStep(pool)
		run := step.Run
		step.Run = func(ctx context.Context) error {
			close(started)
			err := run(ctx)
			close(closed)
			return err
		}
		result <- server.Shutdown(100*time.Millisecond, step)
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("shutdown never attempted pool close")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "database") {
			t.Fatalf("held lease: got %v, want deadline", err)
		}
	case <-ctx.Done():
		t.Fatal("shutdown blocked on a held connection")
	}
	conn.Release()
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("pool stayed blocked after release")
	}
}
