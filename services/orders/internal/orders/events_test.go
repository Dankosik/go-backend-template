package orders_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"testing"

	"example.com/shop/internal/platform/logtest"
	"example.com/shop/services/orders/internal/diagnostics"
	"example.com/shop/services/orders/internal/orders"
)

type createEvents struct {
	slog.Handler
	t        *testing.T
	messages []string
}

func (e *createEvents) Handle(ctx context.Context, r slog.Record) error {
	if ctx != e.t.Context() || r.NumAttrs() != 0 {
		e.t.Error("expected a fixed event with request context and no attributes")
	}
	e.messages = append(e.messages, r.Message)
	return nil
}

func TestCreateEvents(t *testing.T) {
	key, in, item := request()
	match := orders.StoredDraft{Input: in, Draft: orders.Draft{ID: "private-draft", Status: "draft", Item: item}}
	conflict := match
	conflict.Input.ExpectedPriceMinor++
	failure := errors.New("private-error")
	unknown := fmt.Errorf("private-error: %w", orders.ErrOutcomeUnknown)
	for _, tc := range []struct {
		name                          string
		found, inserted               bool
		record                        orders.StoredDraft
		findErr, catalogErr, writeErr error
		wantErr                       error
		want                          []string
		confirmations                 []bool
	}{
		{name: "failed read", found: true, record: match, findErr: failure, wantErr: failure, want: []string{"draft lookup failed"}},
		{name: "failed catalog", catalogErr: failure, wantErr: failure, want: []string{"catalog lookup failed"}},
		{name: "unpublished product", catalogErr: orders.ErrProductNotFound, wantErr: orders.ErrProductNotFound},
		{name: "failed write", writeErr: failure, wantErr: failure, want: []string{"draft write failed"}},
		{name: "unknown commit", record: match, writeErr: unknown, wantErr: orders.ErrOutcomeUnknown, want: []string{"draft commit unknown"}},
		{name: "replayed", found: true, record: match, want: []string{"draft replayed"}, confirmations: []bool{false}},
		{name: "read conflict", found: true, record: conflict, wantErr: orders.ErrIdempotencyConflict},
		{name: "write conflict", record: conflict, wantErr: orders.ErrIdempotencyConflict},
		{name: "confirmed write", inserted: true, record: match, confirmations: []bool{true}},
		{name: "lost insert race", record: match, confirmations: []bool{false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := &createEvents{Handler: slog.NewJSONHandler(io.Discard, nil), t: t}
			logtest.SetDefault(t, slog.New(events))
			p := ports{
				find: func(context.Context, orders.RequestKey) (orders.StoredDraft, bool, error) {
					return tc.record, tc.found, tc.findErr
				},
				lookup: func(context.Context, string) (orders.ItemSnapshot, error) {
					return item, tc.catalogErr
				},
				insert: func(context.Context, orders.RequestKey, orders.CreateInput, orders.ItemSnapshot) (orders.StoredDraft, bool, error) {
					return tc.record, tc.inserted, tc.writeErr
				},
			}
			var confirmations []bool
			s := orders.NewWithConfirmation(p, p, func(_ context.Context, inserted bool) {
				confirmations = append(confirmations, inserted)
			})
			s.Record = diagnostics.Record
			got, err := s.Create(t.Context(), key, in)
			if !slices.Equal(confirmations, tc.confirmations) {
				t.Fatalf("confirmations = %v, want %v", confirmations, tc.confirmations)
			}
			want := match.Draft
			if tc.wantErr != nil {
				want = orders.Draft{}
			}
			if got != want || !errors.Is(err, tc.wantErr) {
				t.Fatalf("unexpected result %+v, error %v", got, err)
			}
			if !slices.Equal(events.messages, tc.want) {
				t.Fatalf("events = %q, want %q", events.messages, tc.want)
			}
		})
	}
}
