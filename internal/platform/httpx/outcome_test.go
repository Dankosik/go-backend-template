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

func TestPostDefaultOutcomes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var logs bytes.Buffer
		logtest.SetDefault(t, slog.New(slog.NewJSONHandler(&logs, nil)))
		type input struct {
			Count int `json:"count"`
		}
		handler := httpx.Post("/count", httpx.Operation[input, int]{
			Timeout: time.Second, BodyLimit: 32,
			Handle: func(ctx context.Context, in input) (int, error) {
				end, ok := ctx.Deadline()
				if !ok || time.Until(end) != time.Second {
					t.Fatal("expected operation deadline")
				}
				time.Sleep(time.Millisecond)
				if in.Count < 0 {
					return 42, errors.New("PRIVATE-CANARY")
				}
				return in.Count + 1, nil
			},
		})
		for _, tc := range []struct {
			body   string
			status int
			event  string
			took   time.Duration
		}{
			{`{"count":1}`, 200, "request completed", time.Millisecond},
			{`{"count":-1}`, 500, "internal_error", time.Millisecond},
			{`{"extra":"PRIVATE-CANARY"}`, 400, "invalid_request", 0},
			{`null`, 400, "invalid_request", 0},
		} {
			logs.Reset()
			r := httptest.NewRequest(http.MethodPost, "/count?PRIVATE-CANARY", strings.NewReader(tc.body))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			var event struct {
				Msg      string
				Status   int
				Duration *time.Duration
			}
			if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event.Msg != tc.event || event.Status != tc.status ||
				event.Duration == nil || *event.Duration != tc.took || strings.Contains(logs.String(), "PRIVATE-CANARY") {
				t.Errorf("unexpected event: %s", &logs)
			}
			if w.Code != tc.status || w.Code == 200 && w.Body.String() != "2" ||
				strings.Contains(w.Body.String(), "PRIVATE-CANARY") || r.Pattern != "POST /count" {
				t.Errorf("unexpected result for %q: %d %s", r.Pattern, w.Code, w.Body)
			}
		}
	})
}
