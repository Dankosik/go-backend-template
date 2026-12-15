package httpapi_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"example.com/shop/internal/platform/server"
	"example.com/shop/services/orders/internal/httpapi"
	"example.com/shop/services/orders/internal/orders"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

func TestOrdersGuard(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		const secret = "PRIVATE-CANARY"
		calls := 0
		h := httpapi.New(createFunc(func(context.Context, orders.RequestKey, orders.CreateInput) (orders.Draft, error) {
			calls++
			if calls == 1 {
				close(started)
				<-release
				panic(secret)
			}
			return orders.Draft{}, orders.ErrProductNotFound
		}), grant("buyer"), time.Second)
		h = otelhttp.NewHandler(server.GuardHTTP(h, 1, httpapi.GuardError), "POST /orders")
		first := httptest.NewRecorder()
		go func() {
			defer close(done)
			h.ServeHTTP(first, request(validBody))
		}()
		<-started
		second := httptest.NewRecorder()
		h.ServeHTTP(second, request("invalid"))
		multiplexed := httptest.NewRecorder()
		r := request("invalid")
		r.ProtoMajor = 2
		h.ServeHTTP(multiplexed, r)
		close(release)
		<-done
		checkProblem(t, second, 503, "overloaded")
		checkProblem(t, multiplexed, 503, "overloaded")
		if second.Result().Header.Get("Connection") != "close" || multiplexed.Result().Header.Get("Connection") != "" {
			t.Fatal("only HTTP/1 may close a connection to skip an unread body")
		}
		checkProblem(t, first, 500, "internal_error")
		for _, w := range []*httptest.ResponseRecorder{first, second} {
			if w.Result().Header.Get("X-Content-Type-Options") != "nosniff" || strings.Contains(w.Body.String(), secret) {
				t.Fatal("unsafe guard response")
			}
		}
		retry := httptest.NewRecorder()
		h.ServeHTTP(retry, request(validBody))
		checkProblem(t, retry, 404, "product_not_found")
		if calls != 2 {
			t.Errorf("got %d Create calls, want 2", calls)
		}
	})
}
