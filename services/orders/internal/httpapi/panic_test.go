package httpapi_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/server"
	"example.com/shop/services/orders/internal/httpapi"
	"example.com/shop/services/orders/internal/orders"
)

func TestPanicBeforeResponse(t *testing.T) {
	const canary = "PRIVATE-CANARY"
	for _, tc := range []struct {
		name      string
		level     slog.Level
		wantCalls int
	}{
		{"authorization", slog.LevelError, 0},
		{"creation", slog.LevelError, 1},
		{"creation at info level", slog.LevelInfo, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := captureLogs(t, tc.level)
			checks, calls := 0, 0
			h := httpapi.New(createFunc(func(context.Context, orders.RequestKey, orders.CreateInput) (orders.Draft, error) {
				calls++
				panic(canary)
			}), func(*http.Request) (string, error) {
				checks++
				if tc.wantCalls == 0 {
					panic(canary)
				}
				return canary, nil
			}, time.Second)
			w := httptest.NewRecorder()
			server.GuardHTTP(h, 0, httpapi.GuardError).ServeHTTP(w, request(validBody))
			checkProblem(t, w, 500, "internal_error")
			var event struct{ Msg, Level string }
			if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event.Msg == "" || event.Level != "ERROR" {
				t.Fatalf("expected one error event, got %s", logs)
			}
			for _, out := range []string{logs.String(), w.Body.String()} {
				if strings.Contains(out, canary) || strings.Contains(out, "goroutine ") {
					t.Fatal("sensitive panic information exposed")
				}
			}
			if checks != 1 || calls != tc.wantCalls {
				t.Fatalf("checks=%d calls=%d", checks, calls)
			}
		})
	}
}

func requireAbort(t *testing.T, h http.Handler, w http.ResponseWriter) {
	t.Helper()
	defer func() {
		switch got := recover(); got {
		case http.ErrAbortHandler:
			return
		default:
			t.Errorf("expected http.ErrAbortHandler, got %T", got)
		}
	}()
	server.GuardHTTP(h, 0, httpapi.GuardError).ServeHTTP(w, request(validBody))
}

func TestPreserveAbortHandler(t *testing.T) {
	logs := captureLogs(t, slog.LevelInfo)
	h := httpapi.New(noCreate(t), func(*http.Request) (string, error) {
		panic(http.ErrAbortHandler)
	}, time.Second)
	w := httptest.NewRecorder()
	requireAbort(t, h, w)
	if w.Body.Len() != 0 || logs.Len() != 0 {
		t.Fatal("aborted request produced a response or event")
	}
}

type panickingReply struct {
	*httptest.ResponseRecorder
	headers, writes int
}

func (w *panickingReply) WriteHeader(status int) {
	w.headers++
	w.ResponseRecorder.WriteHeader(status)
}

func (w *panickingReply) Write(b []byte) (int, error) {
	w.writes++
	_, _ = w.ResponseRecorder.Write(b[:1])
	panic("private writer error")
}

func TestPanicDuringResponseAborts(t *testing.T) {
	logs := captureLogs(t, slog.LevelInfo)
	for _, status := range []int{201, 409, 500} {
		logs.Reset()
		calls := 0
		h := httpapi.New(createFunc(func(context.Context, orders.RequestKey, orders.CreateInput) (orders.Draft, error) {
			calls++
			switch status {
			case 409:
				return orders.Draft{}, orders.ErrPriceChanged
			case 500:
				panic("private creator error")
			}
			return orders.Draft{ID: "ord_existing"}, nil
		}), grant("buyer"), time.Second)
		w := &panickingReply{ResponseRecorder: httptest.NewRecorder()}
		requireAbort(t, h, w)
		if calls != 1 || w.Code != status || w.headers != 1 || w.writes != 1 || w.Body.Len() != 1 {
			t.Errorf("calls=%d status=%d headers=%d writes=%d body=%s", calls, w.Code, w.headers, w.writes, w.Body)
		}
		if strings.Contains(logs.String(), "private") || strings.Contains(logs.String(), "goroutine ") {
			t.Error("unsafe log after response failure")
		}
		if status == 201 && !strings.Contains(logs.String(), "ERROR") {
			t.Error("missing response abort event")
		}
	}
}
