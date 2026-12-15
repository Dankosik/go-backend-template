package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"example.com/shop/internal/platform/httpx"
	"example.com/shop/services/quotes/internal/domain"
)

type request struct {
	ID       string `json:"product_id"`
	Quantity int64  `json:"quantity"`
}
type response struct {
	Total int64 `json:"total_minor"`
}

func New(s domain.Service, timeout time.Duration) http.Handler {
	return httpx.Post("/quotes", httpx.Operation[request, response]{
		BodyLimit: 1024, Timeout: timeout, Status: http.StatusOK, Event: "quote calculated", InvalidDetail: "Provide a product and quantity.",
		Handle: func(ctx context.Context, in request) (response, error) {
			n, err := s.Total(ctx, in.ID, in.Quantity)
			return response{Total: n}, err
		},
		Error: func(ctx context.Context, w http.ResponseWriter, err error) {
			switch {
			case errors.Is(err, domain.ErrQuantity):
				httpx.Problem(ctx, w, 400, "invalid_request", "Provide a product and quantity from 1 to 1000.")
			case errors.Is(err, domain.ErrNotFound):
				httpx.Problem(ctx, w, 404, "unknown_product", "No quote for this product.")
			case errors.Is(err, domain.ErrShortage):
				httpx.Problem(ctx, w, 409, "shortage", "Insufficient stock.")
			case errors.Is(err, domain.ErrUnavailable):
				httpx.Problem(ctx, w, 503, "unavailable", "Inventory unavailable.")
			case errors.Is(err, domain.ErrInvalidStock):
				httpx.Problem(ctx, w, 502, "invalid_stock", "Stock could not be verified.")
			default:
				httpx.OperationError(ctx, w, err)
			}
		},
	})
}
