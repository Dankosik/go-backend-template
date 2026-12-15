package httpx

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"example.com/shop/internal/platform/server"
)

const internalErrorDetail = "The request could not be completed."

func GuardError(w http.ResponseWriter, r *http.Request, status int) {
	defer func() {
		if recover() != nil {
			panic(http.ErrAbortHandler)
		}
	}()
	if status == http.StatusServiceUnavailable {
		Problem(r.Context(), w, status, "overloaded", "The service is busy. Retry later.")
		return
	}
	server.SkipHTTP1BodyDrain(w, r)
	writeProblem(w, http.StatusInternalServerError, "internal_error", internalErrorDetail)
}

func RejectBeforeRead(w http.ResponseWriter, r *http.Request, status int, code, detail string) {
	server.SkipHTTP1BodyDrain(w, r)
	Problem(r.Context(), w, status, code, detail)
}

func OperationError(ctx context.Context, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		Problem(ctx, w, http.StatusGatewayTimeout, "deadline_exceeded", "The operation exceeded its time budget.")
	case errors.Is(err, context.Canceled):
		Problem(ctx, w, http.StatusServiceUnavailable, "request_canceled", "The operation was canceled.")
	default:
		Problem(ctx, w, http.StatusInternalServerError, "internal_error", internalErrorDetail)
	}
}

func Problem(ctx context.Context, w http.ResponseWriter, status int, code, detail string) {
	logOutcome(ctx, status, code)
	writeProblem(w, status, code, detail)
}

type startedAt struct{}

func logOutcome(ctx context.Context, status int, event string) {
	level := slog.LevelInfo
	if status == http.StatusInternalServerError {
		level = slog.LevelError
	} else if status >= 500 {
		level = slog.LevelWarn
	}
	if start, ok := ctx.Value(startedAt{}).(time.Time); ok {
		slog.Log(ctx, level, event, "status", status, "duration", time.Since(start))
		return
	}
	slog.Log(ctx, level, event, "status", status)
}

func responseHeaders(w http.ResponseWriter, contentType string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", contentType)
}

func writeProblem(w http.ResponseWriter, status int, code, detail string) {
	responseHeaders(w, "application/problem+json")
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, struct {
		Type   string `json:"type"`
		Title  string `json:"title"`
		Status int    `json:"status"`
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}{"about:blank", http.StatusText(status), status, code, detail})
}
