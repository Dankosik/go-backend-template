package httpapi

import (
	"context"
	"encoding/json/v2"
	"errors"
	"net/http"

	"example.com/shop/services/orders/internal/orders"
)

func invalidRequest(w http.ResponseWriter) {
	problem(w, 400, "invalid_request", "Provide a valid idempotency key and order document.")
}

func serviceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, orders.ErrOutcomeUnknown): // Takes priority over the underlying timeout.
		problem(w, 503, "outcome_unknown", "The draft may already exist. Retry the same request with the same Idempotency-Key.")
	case errors.Is(err, orders.ErrInvalidRequest):
		invalidRequest(w)
	case errors.Is(err, orders.ErrProductNotFound):
		problem(w, 404, "product_not_found", "The product was not found.")
	case errors.Is(err, orders.ErrPriceChanged):
		problem(w, 409, "price_changed", "The expected price or currency does not match the catalog.")
	case errors.Is(err, orders.ErrIdempotencyConflict):
		problem(w, 409, "idempotency_conflict", "This key was used with different order parameters.")
	case errors.Is(err, orders.ErrInvalidCatalogReply):
		problem(w, 502, "invalid_catalog_reply", "Catalog returned an invalid product snapshot.")
	case errors.Is(err, context.DeadlineExceeded):
		problem(w, 504, "deadline_exceeded", "The operation exceeded its time budget.")
	case errors.Is(err, orders.ErrCatalogUnavailable):
		problem(w, 503, "catalog_unavailable", "Catalog is unavailable.")
	case errors.Is(err, context.Canceled):
		problem(w, 503, "request_canceled", "The operation was canceled.")
	default:
		problem(w, 500, "internal_error", "The request could not be completed.")
	}
}

func problem(w http.ResponseWriter, status int, code, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, struct {
		Type   string `json:"type"`
		Title  string `json:"title"`
		Status int    `json:"status"`
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}{"about:blank", http.StatusText(status), status, code, detail})
}
