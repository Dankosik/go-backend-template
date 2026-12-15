package grpcserver_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"strings"
	"testing"
	"time"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/services/catalog/internal/catalog"
	"example.com/shop/services/catalog/internal/grpcserver"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type lookupFunc func(context.Context, string) (catalog.Product, error)

func (f lookupFunc) GetProduct(ctx context.Context, id string) (catalog.Product, error) {
	return f(ctx, id)
}

func TestPublishedProduct(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("marker", "request"))
	id := strings.Repeat("a", 124) + "X._-"
	for _, price := range []int64{0, 1250} {
		t.Run(fmt.Sprint(price), func(t *testing.T) {
			srv := grpcserver.New(lookupFunc(func(got context.Context, key string) (catalog.Product, error) {
				end, ok := got.Deadline()
				want, _ := ctx.Deadline()
				if !ok || !end.Equal(want) || key != id || len(metadata.ValueFromIncomingContext(got, "marker")) != 1 {
					t.Fatalf("lookup lost request ID, deadline or metadata")
				}
				return catalog.Product{ProductID: id, Title: "Tea", UnitPriceMinor: price, Currency: "RUB"}, nil
			}))
			got, err := srv.GetProduct(ctx, &catalogv1.GetProductRequest{ProductId: id})
			if err != nil || got.GetProductId() != id || got.GetTitle() != "Tea" || got.GetCurrency() != "RUB" || got.UnitPriceMinor == nil || got.GetUnitPriceMinor() != price {
				t.Fatalf("reply = %v, %v", got, err)
			}
		})
	}
}

func TestDisplayTitlePresence(t *testing.T) {
	for _, title := range []string{"", "Tea 100 g"} {
		srv := grpcserver.New(lookupFunc(func(context.Context, string) (catalog.Product, error) {
			return catalog.Product{ProductID: "p1", Title: "Tea", DisplayTitle: title, Currency: "RUB"}, nil
		}))
		got, err := srv.GetProduct(t.Context(), &catalogv1.GetProductRequest{ProductId: "p1"})
		if err != nil || got.GetTitle() != "Tea" || got.GetDisplayTitle() != title || (got.DisplayTitle == nil) != (title == "") {
			t.Fatalf("display title %q: got %v, error %v", title, got, err)
		}
	}
}

func TestInvalidRequestNeverLooksUp(t *testing.T) {
	srv := grpcserver.New(lookupFunc(func(context.Context, string) (catalog.Product, error) {
		t.Fatal("unexpected lookup")
		return catalog.Product{}, nil
	}))
	for _, req := range []*catalogv1.GetProductRequest{nil, {}, {ProductId: "p 1"}, {ProductId: "p/1"}, {ProductId: "p\n"}, {ProductId: "caf\u00e9"}, {ProductId: strings.Repeat("p", 129)}} {
		got, err := srv.GetProduct(t.Context(), req)
		if got != nil || status.Code(err) != codes.InvalidArgument {
			t.Errorf("request %v: reply = %v, %v", req, got, err)
		}
	}
}

func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	previous, writer, flags := slog.Default(), log.Writer(), log.Flags()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() {
		slog.SetDefault(previous)
		log.SetOutput(writer)
		log.SetFlags(flags)
	})
	return &logs
}

func TestLookupErrors(t *testing.T) {
	const canary = "sensitive-test-marker"
	for _, tc := range []struct {
		err   error
		code  codes.Code
		event string
	}{
		{catalog.ErrProductNotFound, codes.NotFound, "product_not_found"},
		{catalog.ErrInvalidProductID, codes.InvalidArgument, "invalid_product_id"},
		{context.DeadlineExceeded, codes.DeadlineExceeded, "deadline_exceeded"},
		{context.Canceled, codes.Canceled, "request_canceled"},
		{errors.New("database failure"), codes.Unavailable, "catalog_unavailable"},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			logs := captureLogs(t)
			srv := grpcserver.New(lookupFunc(func(context.Context, string) (catalog.Product, error) {
				return catalog.Product{ProductID: canary + "-partial"}, fmt.Errorf("%s: %w", canary, tc.err)
			}))
			got, err := srv.GetProduct(t.Context(), &catalogv1.GetProductRequest{ProductId: canary + "-request"})
			if got != nil || status.Code(err) != tc.code || strings.Contains(err.Error(), canary) {
				t.Fatalf("reply = %v, %v", got, err)
			}
			var event struct{ Msg string }
			if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event.Msg != tc.event || strings.Contains(logs.String(), canary) {
				t.Fatalf("expected one safe %q event, got %s", tc.event, logs)
			}
		})
	}
}

func TestCanceledRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Unix(1, 0))
	defer stop()
	srv := grpcserver.New(lookupFunc(func(context.Context, string) (catalog.Product, error) {
		t.Fatal("unexpected lookup")
		return catalog.Product{}, nil
	}))
	for _, tc := range []struct {
		ctx   context.Context
		id    string
		code  codes.Code
		event string
	}{
		{ctx, "p1", codes.Canceled, "request_canceled"},
		{expired, "p1", codes.DeadlineExceeded, "deadline_exceeded"},
		{ctx, "bad id", codes.InvalidArgument, "invalid_product_id"},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			logs := captureLogs(t)
			got, err := srv.GetProduct(tc.ctx, &catalogv1.GetProductRequest{ProductId: tc.id})
			if got != nil || status.Code(err) != tc.code {
				t.Fatalf("reply = %v, %v", got, err)
			}
			var event struct{ Msg string }
			if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event.Msg != tc.event {
				t.Fatalf("expected one %q event, got %s", tc.event, logs)
			}
		})
	}
}

func TestCancellationDuringLookup(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv := grpcserver.New(lookupFunc(func(child context.Context, _ string) (catalog.Product, error) {
		cancel()
		if child.Err() != context.Canceled {
			t.Fatal("lookup lost request cancellation")
		}
		return catalog.Product{}, errors.New("read interrupted")
	}))
	got, err := srv.GetProduct(ctx, &catalogv1.GetProductRequest{ProductId: "p1"})
	if got != nil || status.Code(err) != codes.Canceled {
		t.Fatalf("reply = %v, %v", got, err)
	}
}
