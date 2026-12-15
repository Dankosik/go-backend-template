package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"example.com/shop/services/orders/internal/httpapi"
	"example.com/shop/services/orders/internal/orders"
)

func TestReplayRechecksAccessAndBuyer(t *testing.T) {
	var keys []orders.RequestKey
	create := createFunc(func(_ context.Context, key orders.RequestKey, _ orders.CreateInput) (orders.Draft, error) {
		keys = append(keys, key)
		return orders.Draft{ID: "private-" + key.BuyerID}, nil
	})
	buyer := "A"
	var accessErr error
	h := httpapi.New(create, func(*http.Request) (string, error) { return buyer, accessErr }, time.Second)
	attempt := func() *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r := request(validBody)
		r.Header.Set("X-Buyer-ID", "A")
		r.URL.RawQuery = "buyer_id=A"
		h.ServeHTTP(w, r)
		return w
	}
	checkDraft := func(id string) {
		t.Helper()
		w := attempt()
		var draft orders.Draft
		if err := json.Unmarshal(w.Body.Bytes(), &draft); err != nil || w.Code != 201 || draft.ID != id {
			t.Fatalf("expected draft %q, got %d %s", id, w.Code, w.Body)
		}
	}
	checkDraft("private-A")
	checkDraft("private-A")
	accessErr = fmt.Errorf("revoked: %w", httpapi.ErrAccessDenied)
	denied := attempt()
	checkProblem(t, denied, 403, "forbidden")
	if strings.Contains(denied.Body.String(), "private-A") {
		t.Fatal("revoked buyer received a stored draft")
	}
	buyer, accessErr = "B", nil
	checkDraft("private-B")
	want := []orders.RequestKey{
		{BuyerID: "A", Key: "demo-001"},
		{BuyerID: "A", Key: "demo-001"},
		{BuyerID: "B", Key: "demo-001"},
	}
	if !slices.Equal(keys, want) {
		t.Fatalf("Create keys = %+v", keys)
	}
}

func TestAuthorizationFailsBeforeValidation(t *testing.T) {
	const canary = "PRIVATE-CANARY"
	for _, tc := range []struct {
		name, buyer string
		err         error
		status      int
		code        string
	}{
		{"denied", canary, fmt.Errorf("%s: %w", canary, httpapi.ErrAccessDenied), 403, "forbidden"},
		{"partial", canary, errors.New(canary), 503, "authorization_unavailable"},
		{"provider timeout", canary, context.DeadlineExceeded, 503, "authorization_unavailable"},
		{"empty", "", nil, 503, "authorization_unavailable"},
		{"blank", "  ", nil, 503, "authorization_unavailable"},
		{"invalid", canary + "/", nil, 503, "authorization_unavailable"},
		{"long", strings.Repeat("x", 129), nil, 503, "authorization_unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t, slog.LevelInfo)
			h := httpapi.New(noCreate(t), func(*http.Request) (string, error) {
				return tc.buyer, tc.err
			}, time.Second)
			malformed := request(canary)
			malformed.Header.Del("Idempotency-Key")
			malformed.Header.Del("Content-Type")
			for _, r := range []*http.Request{request(validBody), malformed} {
				logs.Reset()
				w := httptest.NewRecorder()
				h.ServeHTTP(w, r)
				checkSafeProblem(t, w, logs, tc.status, tc.code, canary)
				if rest, err := io.ReadAll(r.Body); err != nil || int64(len(rest)) != r.ContentLength {
					t.Fatal("unauthorized body consumed")
				}
			}
		})
	}
}

func TestCanceledAuthorization(t *testing.T) {
	for _, before := range []bool{true, false} {
		ctx, cancel := context.WithCancel(t.Context())
		if before {
			cancel()
		}
		h := httpapi.New(noCreate(t), func(*http.Request) (string, error) {
			if before {
				t.Error("canceled request reached authorization")
			}
			cancel()
			return "buyer", nil
		}, time.Second)
		w := httptest.NewRecorder()
		r := request(validBody).WithContext(ctx)
		h.ServeHTTP(w, r)
		cancel()
		checkProblem(t, w, 503, "request_canceled")
		if rest, err := io.ReadAll(r.Body); err != nil || string(rest) != validBody {
			t.Fatal("canceled request body consumed")
		}
	}
}

type cancelAtEOF struct {
	*strings.Reader
	cancel context.CancelFunc
}

func (r cancelAtEOF) Read(p []byte) (int, error) {
	n, err := r.Reader.Read(p)
	if r.Len() == 0 {
		r.cancel()
		return n, io.EOF
	}
	return n, err
}

func TestCanceledAtEndOfDocument(t *testing.T) {
	for _, tc := range []struct {
		body   string
		status int
		code   string
	}{
		{"{}", 400, "invalid_request"},
		{validBody, 503, "request_canceled"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r := request(tc.body).WithContext(ctx)
			r.Body = io.NopCloser(cancelAtEOF{strings.NewReader(tc.body), cancel})
			w := httptest.NewRecorder()
			httpapi.New(noCreate(t), grant("buyer"), time.Second).ServeHTTP(w, r)
			checkProblem(t, w, tc.status, tc.code)
		})
	}
}

func TestAuthorizationUsesHandlerDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := httpapi.New(noCreate(t), func(r *http.Request) (string, error) {
			if d, ok := r.Context().Deadline(); !ok || time.Until(d) != time.Second {
				t.Fatal("missing handler deadline")
			}
			<-r.Context().Done()
			return "buyer", httpapi.ErrAccessDenied
		}, time.Second)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, request(validBody))
		checkProblem(t, w, 504, "deadline_exceeded")
	})
}
