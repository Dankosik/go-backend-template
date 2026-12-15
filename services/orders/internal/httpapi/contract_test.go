package httpapi_test

import (
	"context"
	"example.com/shop/internal/platform/httpx"
	"example.com/shop/internal/platform/testkit"
	"example.com/shop/services/orders/internal/httpapi"
	"example.com/shop/services/orders/internal/orders"
	"net/http"
	"testing"
	"time"
)

func TestOrderEndpoint(t *testing.T) {
	h := httpapi.New(createFunc(func(context.Context, orders.RequestKey, orders.CreateInput) (orders.Draft, error) {
		return orders.Draft{ID: "confirmed"}, nil
	}), grant("buyer"), time.Second)
	testkit.CheckJSONEndpoint(t, testkit.JSONEndpoint{
		Handler: httpx.Handler(h, "POST /orders", 2), Path: "/orders", ValidRequest: validBody, Headers: http.Header{"Idempotency-Key": {"test"}}, BodyLimit: 16 << 10, Status: 201,
	})
}
