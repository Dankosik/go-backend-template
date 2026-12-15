package httpclient

import (
	"context"
	"errors"
	"io"
	"math"
	"net"
	"net/http"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

type transport struct {
	http.RoundTripper
	base *http.Transport
}

func (t transport) CloseIdleConnections() {
	t.base.CloseIdleConnections()
}

func New(timeout time.Duration) (*http.Client, error) {
	if timeout <= 0 || timeout > 5*time.Minute {
		return nil, errors.New("HTTP client timeout must be positive and at most 5m")
	}
	base := &http.Transport{
		DialContext:            (&net.Dialer{Timeout: min(timeout, 5*time.Second)}).DialContext,
		ForceAttemptHTTP2:      true,
		TLSHandshakeTimeout:    min(timeout, 5*time.Second),
		ResponseHeaderTimeout:  timeout,
		ExpectContinueTimeout:  min(timeout, time.Second),
		MaxResponseHeaderBytes: 16 << 10,
		MaxIdleConns:           100,
		MaxConnsPerHost:        100,
		IdleConnTimeout:        90 * time.Second,
	}
	return &http.Client{
		Transport: transport{RoundTripper: otelhttp.NewTransport(base), base: base},
		Timeout:   timeout,
		CheckRedirect: func(next *http.Request, _ []*http.Request) error {
			if next.Body != nil {
				_ = next.Body.Close()
			}
			return http.ErrUseLastResponse
		},
	}, nil
}

func Do(client *http.Client, req *http.Request, limit int64) (status int, data []byte, err error) {
	if limit <= 0 || limit == math.MaxInt64 {
		if req.Body != nil {
			_ = req.Body.Close()
		}
		return 0, nil, errors.New("invalid HTTP response limit")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, safeError(req.Context(), err)
	}
	defer func() {
		if resp.Body.Close() != nil && err == nil {
			data, err = nil, errors.New("HTTP response close failed")
		}
	}()
	status = resp.StatusCode
	if status == http.StatusSwitchingProtocols {
		return status, nil, errors.New("HTTP protocol switch refused")
	}
	if req.Method != http.MethodHead && resp.ContentLength > limit {
		return status, nil, errors.New("HTTP response too large")
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return status, nil, safeError(req.Context(), err)
	}
	if int64(len(data)) > limit {
		return status, nil, errors.New("HTTP response too large")
	}
	return status, data, nil
}

func safeError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	case errors.Is(err, context.Canceled):
		return context.Canceled
	default:
		return errors.New("HTTP exchange failed")
	}
}
