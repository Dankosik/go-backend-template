package httpx

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"strings"

	"example.com/shop/internal/platform/server"
)

func ReadJSON(ctx context.Context, w http.ResponseWriter, r *http.Request, limit int64, dst any, invalidDetail string) bool {
	if !jsonContent(r.Header) {
		RejectBeforeRead(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type", "Send uncompressed UTF-8 application/json.")
		return false
	}
	if r.ContentLength > limit {
		server.SkipHTTP1BodyDrain(w, r)
		bodyTooLarge(ctx, w, limit)
		return false
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		var tooLarge *http.MaxBytesError
		switch {
		case errors.As(err, &tooLarge):
			bodyTooLarge(ctx, w, limit)
		case errors.Is(err, os.ErrDeadlineExceeded), ctx.Err() != nil:
			Problem(ctx, w, http.StatusRequestTimeout, "request_timeout", "The request body was not received in time.")
		default:
			Problem(ctx, w, http.StatusBadRequest, "invalid_request", invalidDetail)
		}
		return false
	}
	if err := json.Unmarshal(data, dst, json.RejectUnknownMembers(true)); err != nil {
		Problem(ctx, w, http.StatusBadRequest, "invalid_request", invalidDetail)
		return false
	}
	return true
}

func bodyTooLarge(ctx context.Context, w http.ResponseWriter, limit int64) {
	Problem(ctx, w, http.StatusRequestEntityTooLarge, "body_too_large", fmt.Sprintf("Limit the request body to %d bytes.", limit))
}

func jsonContent(h http.Header) bool {
	if enc := h.Values("Content-Encoding"); len(enc) != 0 && (len(enc) != 1 || !strings.EqualFold(enc[0], "identity")) {
		return false
	}
	types := h.Values("Content-Type")
	if len(types) != 1 {
		return false
	}
	mediaType, params, err := mime.ParseMediaType(types[0])
	return err == nil && mediaType == "application/json" &&
		(len(params) == 0 || len(params) == 1 && strings.EqualFold(params["charset"], "utf-8"))
}

func WriteJSON(ctx context.Context, w http.ResponseWriter, status int, value any, event string) error {
	result, err := json.Marshal(value)
	if err != nil {
		return errors.New("cannot encode JSON response")
	}
	responseHeaders(w, "application/json")
	w.WriteHeader(status)
	if event != "" {
		slog.InfoContext(ctx, event, "status", status)
	}
	_, _ = w.Write(result)
	return nil
}
