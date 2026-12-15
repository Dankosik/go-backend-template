//go:build integration

package app_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"example.com/shop/internal/platform/pg"
	"example.com/shop/internal/platform/server"
)

func TestShutdownWithHeldConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	pool, err := pg.Open(ctx, os.Getenv("ORDERS_DATABASE_URL"), 1)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire: %T", err)
	}
	defer conn.Release()

	// pgx will not complete Close until this test returns the checked-out lease.
	started := make(chan struct{})
	closed := make(chan struct{})
	result := make(chan error, 1)
	go func() {
		result <- server.Shutdown(100*time.Millisecond, func(context.Context) error {
			close(started)
			pool.Close()
			close(closed)
			return nil
		})
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("shutdown never attempted pool close")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.DeadlineExceeded) {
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
