package app

import (
	"testing"
	"time"

	"example.com/shop/internal/platform/httpx"
	"example.com/shop/internal/platform/testkit"
)

func TestEndpoint(t *testing.T) {
	op := operation()
	op.Timeout = time.Second
	h := httpx.Handler(httpx.Post("/discounts", op), "POST /discounts", 2)
	testkit.CheckJSONEndpoint(t, testkit.JSONEndpoint{Handler: h, Path: "/discounts", ValidRequest: `{"subtotal_minor":67250}`, BodyLimit: 1024, Status: 200})
}
