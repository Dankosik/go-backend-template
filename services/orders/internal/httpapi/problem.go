package httpapi

import (
	"context"
	"errors"
	"net/http"

	"example.com/shop/internal/platform/httpx"
	"example.com/shop/services/orders/internal/orders"
)

const invalidRequestDetail = "Provide a valid idempotency key and order document."

func serviceError(ctx context.Context, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, orders.ErrOutcomeUnknown):
		httpx.Problem(ctx, w, 503, "outcome_unknown", "The draft may already exist. Retry the same request with the same Idempotency-Key.")
	case errors.Is(err, ErrAccessDenied):
		httpx.Problem(ctx, w, 403, "forbidden", "You cannot create or replay this order.")
	case errors.Is(err, errAuthorizationUnavailable):
		httpx.Problem(ctx, w, 503, "authorization_unavailable", "Order access could not be verified.")
	case errors.Is(err, orders.ErrInvalidRequest):
		httpx.Problem(ctx, w, 400, "invalid_request", invalidRequestDetail)
	case errors.Is(err, orders.ErrProductNotFound):
		httpx.Problem(ctx, w, 404, "product_not_found", "The product was not found.")
	case errors.Is(err, orders.ErrPriceChanged):
		httpx.Problem(ctx, w, 409, "price_changed", "The expected price or currency does not match the catalog.")
	case errors.Is(err, orders.ErrIdempotencyConflict):
		httpx.Problem(ctx, w, 409, "idempotency_conflict", "This key was used with different order parameters.")
	case errors.Is(err, orders.ErrInvalidCatalogReply):
		httpx.Problem(ctx, w, 502, "invalid_catalog_reply", "Catalog returned an invalid product snapshot.")
	case errors.Is(err, context.DeadlineExceeded):
		httpx.OperationError(ctx, w, err)
	case errors.Is(err, orders.ErrCatalogUnavailable):
		httpx.Problem(ctx, w, 503, "catalog_unavailable", "Catalog is unavailable.")
	default:
		httpx.OperationError(ctx, w, err)
	}
}
