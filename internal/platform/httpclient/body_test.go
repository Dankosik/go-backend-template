package httpclient_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"example.com/shop/internal/platform/httpclient"
)

type observedBody struct {
	reader               io.Reader
	reads, bytes, closes int
	closeErr             error
}

func (b *observedBody) Read(data []byte) (int, error) {
	b.reads++
	n, err := b.reader.Read(data)
	b.bytes += n
	return n, err
}

func (b *observedBody) Close() error {
	b.closes++
	return b.closeErr
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func exchange(t *testing.T, resp *http.Response, limit int64) ([]byte, error) {
	t.Helper()
	c := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) { return resp, nil })}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	status, data, err := httpclient.Do(c, req, limit)
	if status != resp.StatusCode {
		t.Fatalf("got status %d, want %d", status, resp.StatusCode)
	}
	return data, err
}

func TestReadBodyRejectsUpgradeWithoutReading(t *testing.T) {
	body := &observedBody{reader: strings.NewReader("private")}
	resp := &http.Response{StatusCode: http.StatusSwitchingProtocols, Status: "101 private", Body: body, ContentLength: -1}
	data, err := exchange(t, resp, 32)
	if data != nil || err == nil || strings.Contains(err.Error(), "private") || body.reads != 0 || body.closes != 1 {
		t.Fatalf("upgrade: data=%q, error=%v, reads=%d, closes=%d", data, err, body.reads, body.closes)
	}
}

func TestInvalidLimitBeforeDispatch(t *testing.T) {
	c := &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid limit dispatched a request")
		return nil, nil
	})}
	for _, limit := range []int64{-1, 0, math.MaxInt64} {
		body := &observedBody{reader: strings.NewReader("private")}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "http://example.test", body)
		if err != nil {
			t.Fatal(err)
		}
		if status, data, err := httpclient.Do(c, req, limit); status != 0 || data != nil || err == nil || body.closes != 1 {
			t.Fatal("expected rejection and release before dispatch")
		}
	}
}

func TestPrivateCancellationCauses(t *testing.T) {
	cause := errors.New("private reason")
	canceled, cancel := context.WithCancelCause(t.Context())
	cancel(cause)
	expired, stop := context.WithTimeoutCause(t.Context(), -time.Second, cause)
	defer stop()
	for _, ctx := range []context.Context{canceled, expired} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:1", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, data, err := httpclient.Do(clientWithTimeout(t, time.Second), req, 1)
		if data != nil || !errors.Is(err, ctx.Err()) || strings.Contains(err.Error(), cause.Error()) {
			t.Fatalf("expected a safe %v", ctx.Err())
		}
	}
}

func TestReadBodyLimits(t *testing.T) {
	for _, tc := range []struct {
		name          string
		length, limit int64
		wantBytes     int
		want          string
	}{
		{"known oversized", 7, 4, 0, ""},
		{"stream oversized", -1, 4, 5, ""},
		{"understated length", 2, 4, 5, ""},
		{"exact", 7, 7, 7, "private"},
		{"stream", -1, 8, 7, "private"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &observedBody{reader: strings.NewReader("private")}
			resp := &http.Response{StatusCode: http.StatusServiceUnavailable, ContentLength: tc.length, Body: body}
			data, err := exchange(t, resp, tc.limit)
			if body.closes != 1 || body.bytes != tc.wantBytes || tc.wantBytes == 0 && body.reads != 0 {
				t.Fatalf("bytes=%d reads=%d closes=%d, want %d bytes and one close", body.bytes, body.reads, body.closes, tc.wantBytes)
			}
			if tc.want == "" {
				if err == nil || data != nil || strings.Contains(err.Error(), "private") {
					t.Fatalf("invalid response returned %q, %v", data, err)
				}
			} else if err != nil || string(data) != tc.want {
				t.Fatalf("non-2xx response returned %q, %v", data, err)
			}
		})
	}
}

func TestReadBodyDiscardsPartialDataAndRedactsErrors(t *testing.T) {
	failed := &observedBody{reader: strings.NewReader("data"), closeErr: errors.New("private")}
	if data, err := exchange(t, &http.Response{StatusCode: 200, Body: failed}, 32); err == nil || data != nil || failed.closes != 1 || strings.Contains(err.Error(), "private") {
		t.Fatal("close failure returned data or an unsafe error")
	}
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded, io.ErrUnexpectedEOF} {
		reader := io.MultiReader(strings.NewReader("private"), iotest.ErrReader(fmt.Errorf("private: %w", cause)))
		body := &observedBody{reader: reader}
		resp := &http.Response{StatusCode: http.StatusOK, Body: body, ContentLength: -1}
		data, err := exchange(t, resp, 32)
		if data != nil || err == nil || strings.Contains(err.Error(), "private") || body.closes != 1 {
			t.Fatalf("%v: data=%q, error=%v, closes=%d", cause, data, err, body.closes)
		}
		if !errors.Is(cause, io.ErrUnexpectedEOF) && !errors.Is(err, cause) {
			t.Fatalf("%v: lost cancellation, got %v", cause, err)
		}
	}
}
