package httpx_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"example.com/shop/internal/platform/httpx"
	"example.com/shop/internal/platform/logtest"
)

type quantity struct {
	Units int `json:"units"`
}

func TestPostTypedAction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		logtest.SetDefault(t, slog.New(slog.NewJSONHandler(&logs, nil)))
		var call context.Context
		const body = `{"units":3}`
		h := httpx.Post("/quote", httpx.Operation[quantity, int]{
			Timeout: 250 * time.Millisecond, BodyLimit: int64(len(body)),
			Handle: func(ctx context.Context, in quantity) (int, error) {
				if end, ok := ctx.Deadline(); !ok || time.Until(end) != 250*time.Millisecond || call != nil {
					t.Fatal("expected a single call within the operation budget")
				}
				call = ctx
				return in.Units * 2, nil
			},
		})
		r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/quote", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if call == nil || !errors.Is(call.Err(), context.Canceled) || r.Context().Err() != nil || r.Pattern != "POST /quote" {
			t.Fatal("operation did not release its own context or preserve the route")
		}
		if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Cache-Control") != "no-store" ||
			w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Body.String() != "6" {
			t.Fatalf("unexpected response: %d %v %s", w.Code, w.Header(), w.Body)
		}
		var event struct {
			Msg    string
			Status int
		}
		if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event.Msg != "request completed" || event.Status != 200 {
			t.Fatalf("unexpected completion event: %s", &logs)
		}
	})
}

func TestPostRejectsInvalidInputBeforeAction(t *testing.T) {
	h := httpx.Post("/quote", httpx.Operation[quantity, int]{
		Timeout: time.Second, BodyLimit: 32,
		Handle: func(context.Context, quantity) (int, error) {
			t.Error("invalid input reached action")
			return 0, nil
		},
	})
	for _, body := range []string{"null", `{"Units":1}`, `{"units":1,"extra":2}`, `{"units":1,"units":2}`, `{}{}`} {
		r := httptest.NewRequest(http.MethodPost, "/quote", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		var problem struct{ Code, Detail string }
		if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil || w.Code != 400 ||
			problem.Code != "invalid_request" || problem.Detail != "Provide a valid JSON document." {
			t.Errorf("%s: got %d %s", body, w.Code, w.Body)
		}
	}
}

func TestPostDeadlineAndEncodingErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := httpx.Post("/quote", httpx.Operation[quantity, string]{
			Timeout: time.Second, BodyLimit: 32,
			Handle: func(ctx context.Context, in quantity) (string, error) {
				if in.Units == 1 {
					<-ctx.Done()
					return "", ctx.Err()
				}
				return "private\xff", nil
			},
		})
		for _, tc := range []struct {
			body   string
			status int
			code   string
		}{
			{`{"units":1}`, 504, "deadline_exceeded"},
			{`{"units":2}`, 500, "internal_error"},
		} {
			r := httptest.NewRequest(http.MethodPost, "/quote", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			var problem struct{ Code string }
			if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil || w.Code != tc.status || problem.Code != tc.code ||
				w.Header().Get("Content-Type") != "application/problem+json" || strings.Contains(w.Body.String(), "private") {
				t.Errorf("%s: got %d %s", tc.body, w.Code, w.Body)
			}
		}
	})
}

func TestPostRequiresOneActionAndJSONStatus(t *testing.T) {
	handle := func(context.Context, quantity) (int, error) { return 0, nil }
	bind := func(*http.Request) (httpx.Action[quantity, int], error) { return handle, nil }
	for _, tc := range []struct {
		name   string
		change func(*httpx.Operation[quantity, int])
	}{
		{"missing action", func(op *httpx.Operation[quantity, int]) { op.Handle = nil }},
		{"ambiguous action", func(op *httpx.Operation[quantity, int]) { op.Bind = bind }},
		{"unbounded body", func(op *httpx.Operation[quantity, int]) { op.BodyLimit = 0 }},
		{"no timeout", func(op *httpx.Operation[quantity, int]) { op.Timeout = 0 }},
		{"no content", func(op *httpx.Operation[quantity, int]) { op.Status = 204 }},
		{"reset content", func(op *httpx.Operation[quantity, int]) { op.Status = 205 }},
		{"redirect", func(op *httpx.Operation[quantity, int]) { op.Status = 302 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			op := httpx.Operation[quantity, int]{Handle: handle, Timeout: time.Second, BodyLimit: 32}
			tc.change(&op)
			defer func() {
				if recover() == nil {
					t.Error("mounted invalid POST operation")
				}
			}()
			_ = httpx.Post("/quote", op)
		})
	}
}
