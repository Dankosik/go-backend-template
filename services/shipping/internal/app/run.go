package app

import (
	"context"
	"errors"
	"net/http"

	"example.com/shop/internal/platform/bootstrap/httpapp"
	"example.com/shop/internal/platform/httpx"
	"example.com/shop/services/shipping/internal/domain"
)

type request struct {
	Grams int64  `json:"grams"`
	Zone  string `json:"zone"`
}
type response struct {
	Amount int64 `json:"fee_minor"`
}

func Run(ctx context.Context) error {
	return httpapp.Local(ctx, "shipping", "/shipping", operation())
}

func operation() httpx.Operation[request, response] {
	return httpx.Operation[request, response]{
		BodyLimit: 1024, Status: http.StatusOK, Event: "shipping calculated",
		InvalidDetail: "Provide 1 to 30000 grams and a local or remote zone.",
		Handle: func(_ context.Context, in request) (response, error) {
			amount, err := domain.Fee(in.Grams, in.Zone)
			return response{Amount: amount}, err
		},
		Error: func(ctx context.Context, w http.ResponseWriter, err error) {
			if errors.Is(err, domain.ErrParcel) {
				httpx.Problem(ctx, w, http.StatusBadRequest, "invalid_request", "Provide 1 to 30000 grams and a local or remote zone.")
				return
			}
			httpx.OperationError(ctx, w, err)
		},
	}
}
