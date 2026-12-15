package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"example.com/shop/internal/platform/httpx"
	"example.com/shop/internal/shared/productid"
	"example.com/shop/services/orders/internal/orders"
)

type Creator interface {
	Create(context.Context, orders.RequestKey, orders.CreateInput) (orders.Draft, error)
}

type AuthorizeCreateOrReplay func(*http.Request) (buyerID string, err error)

var ErrAccessDenied = errors.New("order access denied")

var errAuthorizationUnavailable = errors.New("order authorization unavailable")

type document struct {
	ProductID string `json:"product_id"`
	Price     *int64 `json:"expected_price_minor"`
	Currency  string `json:"currency"`
}

func New(svc Creator, authorize AuthorizeCreateOrReplay, timeout time.Duration) http.Handler {
	if svc == nil || authorize == nil {
		panic("httpapi: invalid orders handler configuration")
	}
	return httpx.Post("/orders", httpx.Operation[document, orders.Draft]{
		Valid: func(body document) bool {
			return body.Price != nil && *body.Price >= 0 && productid.Valid(body.ProductID) && orders.ValidCurrencyCode(body.Currency)
		},
		Timeout:       timeout,
		BodyLimit:     16 << 10,
		Status:        http.StatusCreated,
		Event:         "draft confirmed",
		Error:         serviceError,
		InvalidDetail: invalidRequestDetail,
		Bind: func(r *http.Request) (httpx.Action[document, orders.Draft], error) {
			key, err := requestKey(r, authorize)
			if err != nil {
				return nil, err
			}
			return func(ctx context.Context, body document) (orders.Draft, error) {
				return svc.Create(ctx, key, orders.CreateInput{
					ProductID: body.ProductID, ExpectedPriceMinor: *body.Price, Currency: body.Currency,
				})
			}, nil
		},
	})
}

func requestKey(r *http.Request, authorize AuthorizeCreateOrReplay) (orders.RequestKey, error) {
	buyerID, err := authorize(r.WithContext(r.Context()))
	if errors.Is(err, ErrAccessDenied) {
		return orders.RequestKey{}, ErrAccessDenied
	}
	if err != nil || !orders.ValidRequestToken(buyerID) {
		return orders.RequestKey{}, errAuthorizationUnavailable
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !orders.ValidRequestToken(keys[0]) {
		return orders.RequestKey{}, orders.ErrInvalidRequest
	}
	return orders.RequestKey{BuyerID: buyerID, Key: keys[0]}, nil
}
