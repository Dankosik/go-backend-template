package httpapi_test

import (
	"context"
	"testing"
	"time"

	"example.com/shop/internal/platform/httpx"
	"example.com/shop/internal/platform/testkit"
	"example.com/shop/services/quotes/internal/domain"
	"example.com/shop/services/quotes/internal/httpapi"
)

func TestQuotesEndpoint(t *testing.T) {
	value := func(context.Context, string) (int64, error) { return 10, nil }
	h := httpapi.New(domain.Service{Price: value, Units: value}, time.Second)
	testkit.CheckJSONEndpoint(t, testkit.JSONEndpoint{
		Handler: httpx.Handler(h, "POST /quotes", 2), Path: "/quotes", ValidRequest: `{"product_id":"p1","quantity":1}`, BodyLimit: 1024, Status: 200,
	})
}
