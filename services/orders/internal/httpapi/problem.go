package httpapi

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"example.com/shop/services/orders/internal/orders"
)

type response struct {
	http.ResponseWriter
	started bool
}

func (w *response) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *response) WriteHeader(status int) {
	w.started = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *response) Write(b []byte) (int, error) {
	w.started = true
	return w.ResponseWriter.Write(b)
}

func (w *response) recoverPanic(ctx context.Context) {
	switch recover() {
	case nil:
		return
	case http.ErrAbortHandler:
		panic(http.ErrAbortHandler)
	}
	defer func() {
		if recover() != nil {
			panic(http.ErrAbortHandler)
		}
	}()
	if w.started {
		slog.ErrorContext(ctx, "response aborted")
		panic(http.ErrAbortHandler)
	}
	internalError(ctx, w)
}

func internalError(ctx context.Context, w http.ResponseWriter) {
	problem(ctx, w, 500, "internal_error", "The request could not be completed.")
}

func invalidRequest(ctx context.Context, w http.ResponseWriter) {
	problem(ctx, w, 400, "invalid_request", "Provide a valid idempotency key and order document.")
}

func bodyTooLarge(ctx context.Context, w http.ResponseWriter) {
	problem(ctx, w, 413, "body_too_large", fmt.Sprintf("Limit the request body to %d bytes.", bodyLimit))
}

func serviceError(ctx context.Context, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, orders.ErrOutcomeUnknown):
		problem(ctx, w, 503, "outcome_unknown", "The draft may already exist. Retry the same request with the same Idempotency-Key.")
	case errors.Is(err, orders.ErrInvalidRequest):
		invalidRequest(ctx, w)
	case errors.Is(err, orders.ErrProductNotFound):
		problem(ctx, w, 404, "product_not_found", "The product was not found.")
	case errors.Is(err, orders.ErrPriceChanged):
		problem(ctx, w, 409, "price_changed", "The expected price or currency does not match the catalog.")
	case errors.Is(err, orders.ErrIdempotencyConflict):
		problem(ctx, w, 409, "idempotency_conflict", "This key was used with different order parameters.")
	case errors.Is(err, orders.ErrInvalidCatalogReply):
		problem(ctx, w, 502, "invalid_catalog_reply", "Catalog returned an invalid product snapshot.")
	case errors.Is(err, context.DeadlineExceeded):
		problem(ctx, w, 504, "deadline_exceeded", "The operation exceeded its time budget.")
	case errors.Is(err, orders.ErrCatalogUnavailable):
		problem(ctx, w, 503, "catalog_unavailable", "Catalog is unavailable.")
	case errors.Is(err, context.Canceled):
		problem(ctx, w, 503, "request_canceled", "The operation was canceled.")
	default:
		internalError(ctx, w)
	}
}

func problem(ctx context.Context, w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	level := slog.LevelInfo
	if status == http.StatusInternalServerError {
		level = slog.LevelError
	} else if status >= 500 {
		level = slog.LevelWarn
	}
	slog.Log(ctx, level, code, "status", status)
	_ = json.MarshalWrite(w, struct {
		Type   string `json:"type"`
		Title  string `json:"title"`
		Status int    `json:"status"`
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}{"about:blank", http.StatusText(status), status, code, detail})
}
