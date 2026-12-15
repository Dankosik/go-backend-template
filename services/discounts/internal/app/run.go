package app

import (
	"context"
	"errors"
	"net/http"

	"example.com/shop/internal/platform/bootstrap/httpapp"
	"example.com/shop/internal/platform/httpx"
	"example.com/shop/services/discounts/internal/domain"
)

type request struct {
	Subtotal int64 `json:"subtotal_minor"`
}
type response struct {
	Amount int64 `json:"discount_minor"`
}

func Run(ctx context.Context) error {
	return httpapp.Local(ctx, "discounts", "/discounts", operation())
}

func operation() httpx.Operation[request, response] {
	return httpx.Operation[request, response]{
		BodyLimit: 1024, Status: http.StatusOK, Event: "discounts calculated",
		InvalidDetail: "Provide a positive subtotal in minor units.",
		Handle: func(_ context.Context, in request) (response, error) {
			amount, err := domain.Discount(in.Subtotal)
			return response{Amount: amount}, err
		},
		Error: func(ctx context.Context, w http.ResponseWriter, err error) {
			if errors.Is(err, domain.ErrAmount) {
				httpx.Problem(ctx, w, http.StatusBadRequest, "invalid_request", "Provide a positive subtotal in minor units.")
				return
			}
			httpx.OperationError(ctx, w, err)
		},
	}
}
