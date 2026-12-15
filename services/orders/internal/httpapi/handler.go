package httpapi

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"strings"
	"time"

	"example.com/shop/internal/platform/server"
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
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		release, err := boundRead(ctx, w, r.Body)
		if err != nil {
			server.SkipHTTP1BodyDrain(w, r)
			problem(ctx, w, 500, "internal_error", internalErrorDetail)
			return
		}
		defer release()
		if r.URL.EscapedPath() != "/orders" {
			server.SkipHTTP1BodyDrain(w, r)
			problem(ctx, w, 404, "not_found", "No such route.")
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			server.SkipHTTP1BodyDrain(w, r)
			problem(ctx, w, 405, "method_not_allowed", "Use POST for this route.")
			return
		}
		r.Pattern = "POST /orders"

		if err := ctx.Err(); err != nil {
			server.SkipHTTP1BodyDrain(w, r)
			serviceError(ctx, w, err)
			return
		}
		buyerID, err := authorize(r.WithContext(ctx))
		if ctxErr := ctx.Err(); ctxErr != nil {
			server.SkipHTTP1BodyDrain(w, r)
			serviceError(ctx, w, ctxErr)
			return
		}
		if errors.Is(err, ErrAccessDenied) {
			server.SkipHTTP1BodyDrain(w, r)
			problem(ctx, w, 403, "forbidden", "You cannot create or replay this order.")
			return
		}
		if err != nil || !orders.ValidRequestToken(buyerID) {
			server.SkipHTTP1BodyDrain(w, r)
			problem(ctx, w, 503, "authorization_unavailable", "Order access could not be verified.")
			return
		}

		keys := r.Header.Values("Idempotency-Key")
		if len(keys) != 1 || !orders.ValidRequestToken(keys[0]) {
			server.SkipHTTP1BodyDrain(w, r)
			invalidRequest(ctx, w)
			return
		}
		if !jsonContent(r.Header) {
			server.SkipHTTP1BodyDrain(w, r)
			problem(ctx, w, 415, "unsupported_media_type", "Send uncompressed UTF-8 application/json.")
			return
		}
		if r.ContentLength > bodyLimit {
			server.SkipHTTP1BodyDrain(w, r)
			bodyTooLarge(ctx, w)
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit))
		if err != nil {
			var tooLarge *http.MaxBytesError
			switch {
			case errors.As(err, &tooLarge):
				bodyTooLarge(ctx, w)
			case errors.Is(err, os.ErrDeadlineExceeded), ctx.Err() != nil:
				problem(ctx, w, 408, "request_timeout", "The request body was not received in time.")
			default:
				invalidRequest(ctx, w)
			}
			return
		}
		input, ok := decodeInput(data)
		if !ok {
			invalidRequest(ctx, w)
			return
		}
		if err := ctx.Err(); err != nil {
			serviceError(ctx, w, err)
			return
		}
		draft, err := svc.Create(ctx, orders.RequestKey{BuyerID: buyerID, Key: keys[0]}, input)
		if err != nil {
			serviceError(ctx, w, err)
			return
		}
		result, err := json.Marshal(draft)
		if err != nil {
			serviceError(ctx, w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		slog.InfoContext(ctx, "draft confirmed", "status", http.StatusCreated)
		_, _ = w.Write(result)
	})
}

func decodeInput(data []byte) (orders.CreateInput, bool) {
	var body struct {
		ProductID string `json:"product_id"`
		Price     *int64 `json:"expected_price_minor"`
		Currency  string `json:"currency"`
	}
	if err := json.Unmarshal(data, &body, json.RejectUnknownMembers(true)); err != nil {
		return orders.CreateInput{}, false
	}
	if body.Price == nil || *body.Price < 0 || !orders.ValidProductID(body.ProductID) || !orders.ValidCurrencyCode(body.Currency) {
		return orders.CreateInput{}, false
	}
	return orders.CreateInput{
		ProductID: body.ProductID, ExpectedPriceMinor: *body.Price, Currency: body.Currency,
	}, true
}

func jsonContent(h http.Header) bool {
	if enc := h.Values("Content-Encoding"); len(enc) != 0 && (len(enc) != 1 || !strings.EqualFold(enc[0], "identity")) {
		return false
	}
	types := h.Values("Content-Type")
	if len(types) != 1 {
		return false
	}
	mediaType, params, err := mime.ParseMediaType(types[0])
	return err == nil && mediaType == "application/json" &&
		(len(params) == 0 || len(params) == 1 && strings.EqualFold(params["charset"], "utf-8"))
}

func boundRead(ctx context.Context, w http.ResponseWriter, body io.ReadCloser) (func(), error) {
	deadline, _ := ctx.Deadline()
	err := http.NewResponseController(w).SetReadDeadline(deadline)
	if !errors.Is(err, http.ErrNotSupported) {
		return func() {}, err
	}

	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = body.Close()
		close(done)
	})
	return func() {
		if !stop() {
			<-done
		}
	}, nil
}
