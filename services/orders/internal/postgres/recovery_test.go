//go:build integration

package postgres_test

import (
	"context"
	"errors"
	"io"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"

	"example.com/shop/internal/platform/pgtest"
	"example.com/shop/services/orders/internal/orders"
	"example.com/shop/services/orders/internal/postgres"
)

type lostCommitReply struct{ armed atomic.Bool }

func (f *lostCommitReply) TraceQueryStart(ctx context.Context, _ *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if q.SQL == "commit" {
		f.armed.Store(true)
	}
	return ctx
}

func (*lostCommitReply) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

type beforeCommit struct{ abort bool }

func (f beforeCommit) TraceQueryStart(ctx context.Context, conn *pgx.Conn, q pgx.TraceQueryStartData) context.Context {
	if q.SQL != "commit" {
		return ctx
	}
	if f.abort {
		_, _ = conn.Exec(ctx, "SELECT 1 / 0")
		return ctx
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	return canceled
}

func (beforeCommit) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func TestKnownCommitFailures(t *testing.T) {
	for _, tc := range []struct {
		name  string
		abort bool
		want  error
	}{
		{"canceled before dispatch", false, context.Canceled},
		{"server rolled back", true, pgx.ErrTxCommitRollback},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := pgtest.Context(t)
			config := pgtest.Config(t, "ORDERS_DATABASE_URL")
			config.ConnConfig.Tracer = beforeCommit{abort: tc.abort}
			repo := postgres.New(pgtest.OpenPool(t, ctx, config))
			key, input, item := fixture()
			got, inserted, err := repo.InsertOrLoad(ctx, key, input, item)
			if inserted || got != (orders.StoredDraft{}) || !errors.Is(err, tc.want) || errors.Is(err, orders.ErrOutcomeUnknown) {
				t.Fatalf("expected a known failure without a draft, got %T", err)
			}
			if !tc.abort && !pgconn.SafeToRetry(err) {
				t.Fatal("cancellation did not precede commit dispatch")
			}
			if _, found, err := repo.Find(ctx, key); found || err != nil {
				t.Fatal("expected a confirmed miss after the failed commit")
			}
		})
	}
}

type replyReader struct {
	io.Reader
	fault *lostCommitReply
}

func (r replyReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	if n > 0 && r.fault.armed.Swap(false) {
		return 0, io.ErrUnexpectedEOF
	}
	return n, err
}

func TestLostCommitReplyRecoveredByKey(t *testing.T) {
	ctx := pgtest.Context(t)
	config := pgtest.Config(t, "ORDERS_DATABASE_URL")
	normal := postgres.New(pgtest.OpenPool(t, ctx, config))
	faultyConfig := config.Copy()
	faultyConfig.MaxConns = 1
	faultyConfig.MinConns = 0
	fault := new(lostCommitReply)
	faultyConfig.ConnConfig.Tracer = fault
	faultyConfig.ConnConfig.BuildFrontend = func(r io.Reader, w io.Writer) *pgproto3.Frontend {
		return pgproto3.NewFrontend(replyReader{r, fault}, w)
	}
	faulty := postgres.New(pgtest.OpenPool(t, ctx, faultyConfig))
	key, input, item := fixture()
	got, inserted, err := faulty.InsertOrLoad(ctx, key, input, item)
	if inserted || !errors.Is(err, orders.ErrOutcomeUnknown) || got != (orders.StoredDraft{}) {
		t.Fatalf("lost COMMIT confirmation = %+v, %T; want unknown outcome", got, err)
	}

	winner, found, err := normal.Find(ctx, key)
	if err != nil || !found || winner.Input != input || winner.Draft.ID == "" || winner.Draft.Item != item {
		t.Fatalf("recover by key = %+v, %t, %T", winner, found, err)
	}
	got, inserted, err = normal.InsertOrLoad(ctx, key, input, item)
	if err != nil || inserted || got != winner {
		t.Fatalf("retry after lost confirmation = %+v, %T; want original draft", got, err)
	}
}
