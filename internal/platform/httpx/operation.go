package httpx

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"example.com/shop/internal/platform/server"
)

type Action[I, O any] func(context.Context, I) (O, error)

type Operation[I, O any] struct {
	Valid         func(I) bool
	Handle        Action[I, O]
	Bind          func(*http.Request) (Action[I, O], error)
	Timeout       time.Duration
	BodyLimit     int64
	Status        int
	Event         string
	Error         func(context.Context, http.ResponseWriter, error)
	InvalidDetail string
}

func Post[I, O any](path string, op Operation[I, O]) http.Handler {
	if op.Status == 0 {
		op.Status = http.StatusOK
	}
	if op.Status < 200 || op.Status > 299 || op.Status == http.StatusNoContent || op.Status == http.StatusResetContent {
		panic("httpx: invalid JSON success status")
	}
	return op.mount(path, nil)
}

func Validate[I any](path string, op Operation[I, struct{}], query func(url.Values) (I, bool)) http.Handler {
	op.Status = http.StatusNoContent
	return op.mount(path, query)
}

func (op Operation[I, O]) mount(path string, query func(url.Values) (I, bool)) http.Handler {
	if !strings.HasPrefix(path, "/") || strings.ContainsAny(path, " ?#") || op.Timeout <= 0 || op.BodyLimit <= 0 || (op.Handle == nil) == (op.Bind == nil) {
		panic("httpx: invalid POST operation")
	}
	if op.Error == nil {
		op.Error = OperationError
	}
	if op.InvalidDetail == "" {
		op.InvalidDetail = "Provide a valid JSON document."
	}
	if op.Event == "" {
		op.Event = "request completed"
	}
	return WithTimeout(op.Timeout, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != path {
			RejectBeforeRead(w, r, http.StatusNotFound, "not_found", "No such route.")
			return
		}
		if query != nil && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			r.Pattern = "GET " + path
		} else if r.Method == http.MethodPost {
			r.Pattern = "POST " + path
		} else if query != nil {
			w.Header().Set("Allow", "GET, HEAD, POST")
			RejectBeforeRead(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Use GET, HEAD or POST.")
			return
		} else {
			w.Header().Set("Allow", http.MethodPost)
			RejectBeforeRead(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Use POST for this route.")
			return
		}
		op.serve(w, r, query)
	}))
}

func (op Operation[I, O]) serve(w http.ResponseWriter, r *http.Request, query func(url.Values) (I, bool)) {
	ctx := r.Context()
	handle := op.Handle
	var err error
	if op.Bind != nil && ctx.Err() == nil {
		handle, err = op.Bind(r)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		server.SkipHTTP1BodyDrain(w, r)
		OperationError(ctx, w, ctxErr)
		return
	}
	if err != nil {
		server.SkipHTTP1BodyDrain(w, r)
		op.Error(ctx, w, err)
		return
	}
	if handle == nil {
		RejectBeforeRead(w, r, http.StatusInternalServerError, "internal_error", internalErrorDetail)
		return
	}
	var input *I
	if r.Method == http.MethodPost {
		if !ReadJSON(ctx, w, r, op.BodyLimit, &input, op.InvalidDetail) {
			return
		}
	} else {
		values, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil {
			RejectBeforeRead(w, r, 400, "invalid_request", op.InvalidDetail)
			return
		}
		value, ok := query(values)
		if !ok {
			RejectBeforeRead(w, r, 400, "invalid_request", op.InvalidDetail)
			return
		}
		input = &value
	}
	if input == nil || op.Valid != nil && !op.Valid(*input) {
		Problem(ctx, w, http.StatusBadRequest, "invalid_request", op.InvalidDetail)
		return
	}
	if err := ctx.Err(); err != nil {
		OperationError(ctx, w, err)
		return
	}
	output, err := handle(ctx, *input)
	if err != nil {
		op.Error(ctx, w, err)
		return
	}
	if op.Status == http.StatusNoContent {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(op.Status)
		logOutcome(ctx, op.Status, op.Event)
		return
	}
	if err := WriteJSON(ctx, w, op.Status, output, op.Event); err != nil {
		OperationError(ctx, w, err)
	}
}
