package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"example.com/shop/internal/platform/httpx"
	"example.com/shop/internal/platform/server"
	"example.com/shop/internal/shared/productid"
	"example.com/shop/services/orders/internal/orders"
)

type Creator interface {
	Create(context.Context, orders.RequestKey, orders.CreateInput) (orders.Draft, error)
}

type AuthorizeCreateOrReplay func(*http.Request) (buyerID string, err error)

var ErrAccessDenied = errors.New("order access denied")

const bodyLimit = 16 << 10

func New(svc Creator, authorize AuthorizeCreateOrReplay, timeout time.Duration) http.Handler {
	if svc == nil || authorize == nil || timeout <= 0 {
		panic("httpapi: invalid orders handler configuration")
	}
	return httpx.WithTimeout(timeout, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		if r.URL.EscapedPath() != "/orders" {
			httpx.RejectBeforeRead(w, r, 404, "not_found", "No such route.")
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			httpx.RejectBeforeRead(w, r, 405, "method_not_allowed", "Use POST for this route.")
			return
		}
		r.Pattern = "POST /orders"

		if err := ctx.Err(); err != nil {
			server.SkipHTTP1BodyDrain(w, r)
			httpx.OperationError(ctx, w, err)
			return
		}
		buyerID, err := authorize(r.WithContext(ctx))
		if ctxErr := ctx.Err(); ctxErr != nil {
			server.SkipHTTP1BodyDrain(w, r)
			httpx.OperationError(ctx, w, ctxErr)
			return
		}
		if errors.Is(err, ErrAccessDenied) {
			httpx.RejectBeforeRead(w, r, 403, "forbidden", "You cannot create or replay this order.")
			return
		}
		if err != nil || !orders.ValidRequestToken(buyerID) {
			httpx.RejectBeforeRead(w, r, 503, "authorization_unavailable", "Order access could not be verified.")
			return
		}

		keys := r.Header.Values("Idempotency-Key")
		if len(keys) != 1 || !orders.ValidRequestToken(keys[0]) {
			httpx.RejectBeforeRead(w, r, 400, "invalid_request", invalidRequestDetail)
			return
		}
		var body struct {
			ProductID string `json:"product_id"`
			Price     *int64 `json:"expected_price_minor"`
			Currency  string `json:"currency"`
		}
		if !httpx.ReadJSON(ctx, w, r, bodyLimit, &body, invalidRequestDetail) {
			return
		}
		if body.Price == nil || *body.Price < 0 || !productid.Valid(body.ProductID) || !orders.ValidCurrencyCode(body.Currency) {
			invalidRequest(ctx, w)
			return
		}
		if err := ctx.Err(); err != nil {
			httpx.OperationError(ctx, w, err)
			return
		}
		input := orders.CreateInput{
			ProductID: body.ProductID, ExpectedPriceMinor: *body.Price, Currency: body.Currency,
		}
		draft, err := svc.Create(ctx, orders.RequestKey{BuyerID: buyerID, Key: keys[0]}, input)
		if err != nil {
			serviceError(ctx, w, err)
			return
		}
		if err := httpx.WriteJSON(ctx, w, http.StatusCreated, draft, "draft confirmed"); err != nil {
			httpx.OperationError(ctx, w, err)
		}
	}))
}
