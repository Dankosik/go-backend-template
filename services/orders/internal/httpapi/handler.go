// Package httpapi serves the public Orders draft endpoint.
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
	"regexp"
	"strings"
	"time"

	"example.com/shop/services/orders/internal/orders"
)

// Creator creates a confirmed draft or replays the original one for the key.
type Creator interface {
	Create(context.Context, orders.RequestKey, orders.CreateInput) (orders.Draft, error)
}

const bodyLimit = 16 << 10

var (
	token    = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)
	currency = regexp.MustCompile(`^[A-Z]{3}$`)
)

// New mounts POST /orders for one server-established buyer. It panics on a
// missing service, invalid buyer token or nonpositive timeout. Never derive
// buyerID from request headers, query parameters or the order document.
func New(svc Creator, buyerID string, timeout time.Duration) http.Handler {
	if svc == nil || !token.MatchString(buyerID) || timeout <= 0 {
		panic("httpapi: invalid orders handler configuration")
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		// Bound net/http's body drain even when rejecting before decoding.
		release, err := boundRead(ctx, w, r.Body)
		if err != nil {
			problem(w, 500, "internal_error", "The request could not be completed.")
			return
		}
		defer release()
		if r.URL.EscapedPath() != "/orders" {
			problem(w, 404, "not_found", "No such route.")
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			problem(w, 405, "method_not_allowed", "Use POST for this route.")
			return
		}
		r.Pattern = "POST /orders"

		keys := r.Header.Values("Idempotency-Key")
		if len(keys) != 1 || !token.MatchString(keys[0]) {
			invalidRequest(w)
			return
		}
		if !jsonContent(r.Header) {
			problem(w, 415, "unsupported_media_type", "Send uncompressed UTF-8 application/json.")
			return
		}
		if r.ContentLength > bodyLimit {
			problem(w, 413, "body_too_large", "Limit the request body to 16384 bytes.")
			return
		}
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, bodyLimit))
		if err != nil {
			var tooLarge *http.MaxBytesError
			switch {
			case errors.As(err, &tooLarge):
				problem(w, 413, "body_too_large", "Limit the request body to 16384 bytes.")
			case errors.Is(err, os.ErrDeadlineExceeded), ctx.Err() != nil:
				problem(w, 408, "request_timeout", "The request body was not received in time.")
			default:
				invalidRequest(w)
			}
			return
		}
		input, ok := decodeInput(data)
		if !ok {
			invalidRequest(w)
			return
		}
		if err := ctx.Err(); err != nil {
			serviceError(w, err)
			return
		}
		draft, err := svc.Create(ctx, orders.RequestKey{BuyerID: buyerID, Key: keys[0]}, input)
		if err != nil {
			serviceError(w, err)
			return
		}
		result, err := json.Marshal(draft)
		if err != nil {
			serviceError(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		slog.InfoContext(ctx, "draft confirmed", "status", http.StatusCreated)
		_, _ = w.Write(result) // A lost response must not trigger another Create.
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
	if body.Price == nil || *body.Price < 0 || !token.MatchString(body.ProductID) || !currency.MatchString(body.Currency) {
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
	// Non-network transports may lack socket deadlines. Request.Body's
	// contract requires Close to unblock a concurrent Read.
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
