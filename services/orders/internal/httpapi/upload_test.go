package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"example.com/shop/internal/platform/server"
	"example.com/shop/services/orders/internal/httpapi"
	"example.com/shop/services/orders/internal/orders"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

type readDeadlines struct {
	*httptest.ResponseRecorder
	calls []time.Time
	err   error
}

func (w *readDeadlines) SetReadDeadline(deadline time.Time) error {
	w.calls = append(w.calls, deadline)
	return w.err
}

func TestOrdersRefusalReadDeadlines(t *testing.T) {
	for _, tc := range []struct {
		name   string
		proto  int
		body   string
		err    error
		status int
		code   string
	}{
		{"empty", 1, "", nil, 403, "forbidden"},
		{"multiplexed", 2, validBody, nil, 403, "forbidden"},
		{"canceled", 1, validBody, nil, 503, "request_canceled"},
		{"deadline setup failed", 1, validBody, io.ErrClosedPipe, 500, "internal_error"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			want, _ := ctx.Deadline()
			if tc.code == "request_canceled" {
				cancel()
			}
			r := request(tc.body).WithContext(ctx)
			r.ProtoMajor = tc.proto
			w := &readDeadlines{ResponseRecorder: httptest.NewRecorder(), err: tc.err}
			h := httpapi.New(noCreate(t), func(*http.Request) (string, error) {
				if tc.status != http.StatusForbidden {
					t.Fatal("request reached authorization")
				}
				return "", httpapi.ErrAccessDenied
			}, time.Hour)
			h.ServeHTTP(w, r)
			checkProblem(t, w.ResponseRecorder, tc.status, tc.code)
			if len(w.calls) == 0 || !w.calls[0].Equal(want) {
				t.Fatalf("lost incoming deadline %v: %v", want, w.calls)
			}
			connection := w.Result().Header.Get("Connection")
			if tc.proto == 1 && tc.body != "" {
				if connection != "close" || len(w.calls) != 2 || w.calls[1].IsZero() || w.calls[1].After(time.Now()) {
					t.Fatalf("failed to interrupt upload: connection=%q deadlines=%v", connection, w.calls)
				}
			} else if connection != "" || len(w.calls) != 1 {
				t.Fatalf("interrupted unrelated reads: connection=%q deadlines=%v", connection, w.calls)
			}
		})
	}
}

func TestOrdersRejectBeforeUploadCompletes(t *testing.T) {
	t.Parallel()
	const (
		fixed   = "Content-Length: 2\r\n\r\n{"
		chunked = "Transfer-Encoding: chunked\r\n\r\n2\r\n{"
		key     = "Idempotency-Key: demo-001\r\n"
	)
	for _, tc := range []struct {
		target, headers string
		status          int
		code            string
	}{
		{"POST /other", fixed, 404, "not_found"},
		{"GET /orders", chunked, 405, "method_not_allowed"},
		{"POST /orders", "Authorization: denied\r\n" + fixed, 403, "forbidden"},
		{"POST /orders", "Authorization: offline\r\n" + chunked, 503, "authorization_unavailable"},
		{"POST /orders", "Authorization: cancel\r\n" + fixed, 503, "request_canceled"},
		{"POST /orders", "Authorization: panic\r\n" + fixed, 500, "internal_error"},
		{"POST /orders", "Expect: 100-continue\r\nContent-Length: 2\r\n\r\n", 400, "invalid_request"},
		{"POST /orders", chunked, 400, "invalid_request"},
		{"POST /orders", key + fixed, 415, "unsupported_media_type"},
		{"POST /orders", key + "Content-Type: application/json\r\nContent-Length: 16385\r\n\r\n{", 413, "body_too_large"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			decided := make(chan struct{})
			h := httpapi.New(noCreate(t), func(r *http.Request) (string, error) {
				defer close(decided)
				switch r.Header.Get("Authorization") {
				case "panic":
					panic("private")
				case "denied":
					return "", httpapi.ErrAccessDenied
				case "offline":
					return "", context.DeadlineExceeded
				case "cancel":
					cancel()
				}
				return "buyer", nil
			}, time.Minute)
			h = otelhttp.NewHandler(server.GuardHTTP(h, 1, httpapi.GuardError), "POST /orders")
			s := httptest.NewUnstartedServer(h)
			s.Config.BaseContext = func(net.Listener) context.Context { return ctx }
			s.Start()
			defer s.Close()
			dialer := net.Dialer{Timeout: time.Second}
			conn, err := dialer.DialContext(t.Context(), "tcp", s.Listener.Addr().String())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close() }()
			if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := fmt.Fprintf(conn, "%s HTTP/1.1\r\nHost: local\r\n%s", tc.target, tc.headers); err != nil {
				t.Fatal(err)
			}
			reader := bufio.NewReader(conn)
			if tc.target == "POST /orders" {
				select {
				case <-decided:
				case <-time.After(2 * time.Second):
					t.Fatal("expected authorization before upload")
				}
			}
			res, err := http.ReadResponse(reader, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = res.Body.Close() }()
			body, err := io.ReadAll(res.Body)
			if err != nil {
				t.Fatal(err)
			}
			var problem struct{ Code string }
			if err := json.Unmarshal(body, &problem); err != nil || res.StatusCode != tc.status || problem.Code != tc.code {
				t.Fatalf("got %d %+v %v", res.StatusCode, problem, err)
			}
			if tc.status == 405 && res.Header.Get("Allow") != "POST" {
				t.Error("missing Allow: POST")
			}
			if !res.Close || res.Header.Get("Content-Type") != "application/problem+json" ||
				res.Header.Get("X-Content-Type-Options") != "nosniff" || res.Header.Get("Cache-Control") != "no-store" {
				t.Fatalf("unexpected headers: %v", res.Header)
			}
			if _, err := reader.ReadByte(); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("expected connection close before the upload finished, got %v", err)
			}
		})
	}
}

func TestOrdersKeepAlive(t *testing.T) {
	create := createFunc(func(_ context.Context, key orders.RequestKey, _ orders.CreateInput) (orders.Draft, error) {
		switch key.Key {
		case "down":
			return orders.Draft{}, orders.ErrCatalogUnavailable
		case "failed":
			return orders.Draft{}, errors.New("write failed")
		}
		return orders.Draft{}, nil
	})
	for _, proto := range []int{1, 2} {
		t.Run(fmt.Sprintf("HTTP%d", proto), func(t *testing.T) {
			h := httpapi.New(create, grant("buyer"), time.Minute)
			s := httptest.NewUnstartedServer(server.GuardHTTP(h, 1, httpapi.GuardError))
			var connections atomic.Int32
			s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
				if state == http.StateNew {
					connections.Add(1)
				}
			}
			s.EnableHTTP2 = proto == 2
			s.StartTLS()
			defer s.Close()
			client := s.Client()
			client.Timeout = 3 * time.Second
			unread := ""
			if proto == 2 {
				unread = validBody
			}
			for _, tc := range []struct {
				key, body string
				status    int
			}{
				{"", unread, 400},
				{"demo", validBody, 201},
				{"chunked", validBody, 201},
				{"invalid", "{", 400},
				{"down", validBody, 503},
				{"failed", validBody, 500},
				{"retry", validBody, 201},
			} {
				req, err := http.NewRequestWithContext(t.Context(), "POST", s.URL+"/orders", strings.NewReader(tc.body))
				if err != nil {
					t.Fatal(err)
				}
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Idempotency-Key", tc.key)
				if tc.key == "chunked" {
					req.ContentLength = -1
				}
				res, err := client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				_, err = io.Copy(io.Discard, res.Body)
				_ = res.Body.Close()
				if err != nil || res.StatusCode != tc.status || res.ProtoMajor != proto || res.Close || connections.Load() != 1 {
					t.Fatalf("key %q: got %s %d, close=%t, connections=%d, err=%v", tc.key, res.Proto, res.StatusCode, res.Close, connections.Load(), err)
				}
			}
		})
	}
}
