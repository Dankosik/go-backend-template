package httpx

import (
	"context"
	"errors"
	"net/http"
	"time"

	"example.com/shop/internal/platform/server"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

func NewServer(handler http.Handler, operation string, admission *server.Admission, timeout time.Duration) server.Transport {
	return server.NewHTTP(guarded(handler, operation, admission), timeout)
}

func Handler(handler http.Handler, operation string, maxInFlight int) http.Handler {
	return guarded(handler, operation, server.NewAdmission(maxInFlight))
}

func guarded(handler http.Handler, operation string, admission *server.Admission) http.Handler {
	return otelhttp.NewHandler(admission.GuardHTTP(handler, GuardError), operation)
}

func WithTimeout(timeout time.Duration, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := context.WithValue(r.Context(), startedAt{}, time.Now())
		ctx, cancel := context.WithTimeout(start, timeout)
		defer cancel()
		release, err := boundRead(ctx, w, r)
		if err != nil {
			RejectBeforeRead(w, r, http.StatusInternalServerError, "internal_error", internalErrorDetail)
			return
		}
		defer release()
		request := r.WithContext(ctx)
		defer func() {
			r.Pattern = request.Pattern
			r.MultipartForm = request.MultipartForm
		}()
		next.ServeHTTP(w, request)
	})
}

func boundRead(ctx context.Context, w http.ResponseWriter, r *http.Request) (func(), error) {
	deadline, _ := ctx.Deadline()
	err := http.NewResponseController(w).SetReadDeadline(deadline)
	if !errors.Is(err, http.ErrNotSupported) {
		return func() {}, err
	}
	body := r.Body
	done := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		if body != nil {
			_ = body.Close()
		}
		close(done)
	})
	return func() {
		if !stop() {
			<-done
		}
	}, nil
}
