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
	h := httpx.Handler(httpx.Post("/shipping", op), "POST /shipping", 2)
	testkit.CheckJSONEndpoint(t, testkit.JSONEndpoint{Handler: h, Path: "/shipping", ValidRequest: `{"grams":300,"zone":"local"}`, BodyLimit: 1024, Status: 200})
}
