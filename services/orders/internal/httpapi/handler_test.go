package httpapi_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"example.com/shop/internal/platform/logtest"
	"example.com/shop/services/orders/internal/httpapi"
	"example.com/shop/services/orders/internal/orders"
)

type createFunc func(context.Context, orders.RequestKey, orders.CreateInput) (orders.Draft, error)

func (f createFunc) Create(ctx context.Context, key orders.RequestKey, in orders.CreateInput) (orders.Draft, error) {
	return f(ctx, key, in)
}

const validBody = `{"product_id":"p1","expected_price_minor":0,"currency":"RUB"}`

func request(body string) *http.Request {
	r := httptest.NewRequest("POST", "/orders", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Idempotency-Key", "demo-001")
	return r
}

func grant(buyerID string) httpapi.AuthorizeCreateOrReplay {
	return func(*http.Request) (string, error) { return buyerID, nil }
}

func noCreate(t *testing.T) createFunc {
	t.Helper()
	return func(context.Context, orders.RequestKey, orders.CreateInput) (orders.Draft, error) {
		t.Error("invalid request reached Create")
		return orders.Draft{}, errors.New("unexpected Create")
	}
}

func checkProblem(t *testing.T, w *httptest.ResponseRecorder, status int, code string) string {
	t.Helper()
	res := w.Result()
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != status || res.Header.Get("Content-Type") != "application/problem+json" || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("got %d %v: %s", res.StatusCode, res.Header, w.Body)
	}
	if status == http.StatusMethodNotAllowed && res.Header.Get("Allow") != "POST" {
		t.Error("missing Allow: POST")
	}
	var p struct {
		Type, Title, Code, Detail string
		Status                    int
	}
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil || p.Type != "about:blank" || p.Title != http.StatusText(status) || p.Status != status || p.Code != code || p.Detail == "" {
		t.Fatalf("expected problem %d %q, got %s", status, code, w.Body)
	}
	return p.Detail
}

func TestCreate(t *testing.T) {
	type marker struct{}
	parent, cancel := context.WithTimeout(context.WithValue(t.Context(), marker{}, true), time.Minute)
	defer cancel()
	wantDeadline, _ := parent.Deadline()
	checks, calls := 0, 0
	authorize := func(r *http.Request) (string, error) {
		checks++
		if deadline, ok := r.Context().Deadline(); !ok || !deadline.Equal(wantDeadline) || r.Context().Value(marker{}) != true {
			t.Error("authorization lost incoming deadline or request context")
		}
		if r.Pattern != "POST /orders" || r.Header.Get("Authorization") != "Bearer test" {
			t.Error("authorization did not receive the routed request")
		}
		return "buyer-A", nil
	}
	h := httpapi.New(createFunc(func(ctx context.Context, key orders.RequestKey, in orders.CreateInput) (orders.Draft, error) {
		calls++
		if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(wantDeadline) || ctx.Value(marker{}) != true {
			t.Error("lost incoming deadline or request context")
		}
		if key != (orders.RequestKey{BuyerID: "buyer-A", Key: "demo-001"}) || in != (orders.CreateInput{ProductID: "p1", ExpectedPriceMinor: 0, Currency: "RUB"}) {
			t.Fatalf("Create got %+v, %+v", key, in)
		}
		return orders.Draft{ID: "ord_a", Status: "draft", Item: orders.ItemSnapshot{ProductID: "p1", Title: "Tea", Currency: "RUB"}}, nil
	}), authorize, time.Hour)
	for _, encoding := range []string{"", "Identity"} {

		r := request(validBody + strings.Repeat(" ", 16384-len(validBody))).WithContext(parent)
		r.Header.Set("Content-Type", "application/json; charset=UTF-8")
		if encoding != "" {
			r.Header.Set("Content-Encoding", encoding)
		}
		r.Header.Set("Authorization", "Bearer test")
		r.Header.Set("X-Buyer-ID", "untrusted-header")
		r.URL.RawQuery = "buyer_id=untrusted-query"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		res := w.Result()
		_ = res.Body.Close()
		if res.StatusCode != 201 || res.Header.Get("Content-Type") != "application/json" || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d, %v: %s", res.StatusCode, res.Header, w.Body)
		}
		want := `{"id":"ord_a","item":{"currency":"RUB","product_id":"p1","title":"Tea","unit_price_minor":0},"status":"draft"}`
		got := jsontext.Value(w.Body.Bytes())
		if err := got.Canonicalize(); err != nil || string(got) != want {
			t.Errorf("unexpected draft: %s", w.Body)
		}
	}
	if checks != 2 || calls != 2 {
		t.Fatalf("got %d checks and %d Create calls for two requests", checks, calls)
	}
}

func TestInvalidDocuments(t *testing.T) {
	h := httpapi.New(noCreate(t), grant("buyer"), time.Second)
	for name, body := range map[string]string{
		"missing_price":      `{"product_id":"p1","currency":"RUB"}`,
		"missing_product":    `{"expected_price_minor":0,"currency":"RUB"}`,
		"missing_currency":   `{"product_id":"p1","expected_price_minor":0}`,
		"null_price":         strings.Replace(validBody, "0", "null", 1),
		"negative":           strings.Replace(validBody, "0", "-1", 1),
		"fraction":           strings.Replace(validBody, "0", "0.0", 1),
		"exponent":           strings.Replace(validBody, "0", "1e0", 1),
		"string_price":       strings.Replace(validBody, "0", `"1"`, 1),
		"overflow":           strings.Replace(validBody, "0", "9223372036854775808", 1),
		"wrong_case":         strings.Replace(validBody, "product_id", "PRODUCT_ID", 1),
		"bad_product":        strings.Replace(validBody, "p1", "p 1", 1),
		"bad_currency":       strings.Replace(validBody, "RUB", "rub", 1),
		"buyer_in_body":      strings.Replace(validBody, "}", `,"buyer_id":"client"}`, 1),
		"duplicate":          strings.Replace(validBody, "}", `,"expected_price_minor":0}`, 1),
		"escaped_duplicate":  strings.Replace(validBody, "}", `,"curr\u0065ncy":"USD"}`, 1),
		"invalid_utf8":       strings.Replace(validBody, "p1", "\xff", 1),
		"unpaired_surrogate": strings.Replace(validBody, "p1", `\uD800`, 1),
		"array":              "[" + validBody + "]",
		"empty":              "",
		"null":               "null",
		"trailing_data":      validBody + "x",
		"second_object":      validBody + "{}",
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, request(body))
			checkProblem(t, w, 400, "invalid_request")
		})
	}
}

func TestKey(t *testing.T) {
	h := httpapi.New(noCreate(t), grant("buyer"), time.Second)
	for name, values := range map[string][]string{
		"missing":         nil,
		"empty":           {""},
		"comma_list":      {"a,b"},
		"duplicate_same":  {"a", "a"},
		"duplicate_other": {"a", "b"},
		"spaces":          {"a b"},
		"unicode":         {"clé"},
		"invalid_utf8":    {"k\xff"},
		"length":          {strings.Repeat("a", 129)},
	} {
		t.Run(name, func(t *testing.T) {
			r := request(validBody)
			r.Header.Del("Idempotency-Key")
			for _, v := range values {
				r.Header.Add("Idempotency-Key", v)
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			checkProblem(t, w, 400, "invalid_request")
		})
	}
}

func TestMediaType(t *testing.T) {
	h := httpapi.New(noCreate(t), grant("buyer"), time.Second)
	for name, types := range map[string][]string{
		"missing":    nil,
		"text":       {"text/plain"},
		"duplicate":  {"application/json", "application/json"},
		"charset":    {"application/json; charset=iso-8859-1"},
		"compressed": {"application/json"},
	} {
		t.Run(name, func(t *testing.T) {
			r := request(validBody)
			r.Header.Del("Content-Type")
			for _, v := range types {
				r.Header.Add("Content-Type", v)
			}
			if name == "compressed" {
				r.Header.Set("Content-Encoding", "gzip")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			checkProblem(t, w, 415, "unsupported_media_type")
		})
	}
}

func TestSizeLimit(t *testing.T) {
	h := httpapi.New(noCreate(t), grant("buyer"), time.Second)
	for _, n := range []int64{16385, -1} {
		r := request(validBody + strings.Repeat(" ", 16385-len(validBody)))
		r.ContentLength = n
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		checkProblem(t, w, 413, "body_too_large")
	}
}

func TestMountedRoutes(t *testing.T) {
	h := httpapi.New(noCreate(t), func(*http.Request) (string, error) {
		t.Error("unmatched route reached authorization")
		return "", httpapi.ErrAccessDenied
	}, time.Second)
	for _, path := range []string{"GET /orders", "HEAD /orders", "POST /orders/", "POST /other", "POST /%6frders", "GET /livez"} {
		t.Run(path, func(t *testing.T) {
			method, target, _ := strings.Cut(path, " ")
			r := httptest.NewRequest(method, target, nil)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if target == "/orders" {
				checkProblem(t, w, 405, "method_not_allowed")
			} else {
				checkProblem(t, w, 404, "not_found")
			}
		})
	}
}

func captureLogs(t *testing.T, level slog.Level) *bytes.Buffer {
	t.Helper()
	var logs bytes.Buffer
	logtest.SetDefault(t, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: level})))
	return &logs
}

func checkSafeProblem(t *testing.T, w *httptest.ResponseRecorder, logs *bytes.Buffer, status int, code, canary string) string {
	t.Helper()
	detail := checkProblem(t, w, status, code)
	var event struct {
		Msg, Level string
		Status     int
	}
	level := "INFO"
	switch status {
	case 500:
		level = "ERROR"
	case 502, 503, 504:
		level = "WARN"
	}
	if err := json.Unmarshal(logs.Bytes(), &event); err != nil || event.Msg != code || event.Status != status || event.Level != level {
		t.Fatalf("expected one %s %q event with status %d, got %s", level, code, status, logs)
	}
	for _, out := range []string{logs.String(), w.Body.String(), fmt.Sprint(w.Header())} {
		if strings.Contains(out, canary) || strings.Contains(out, "goroutine ") {
			t.Fatal("sensitive response or log")
		}
	}
	return detail
}

func TestServiceErrors(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		code   string
	}{
		{orders.ErrInvalidRequest, 400, "invalid_request"},
		{orders.ErrProductNotFound, 404, "product_not_found"},
		{orders.ErrPriceChanged, 409, "price_changed"},
		{orders.ErrIdempotencyConflict, 409, "idempotency_conflict"},
		{orders.ErrInvalidCatalogReply, 502, "invalid_catalog_reply"},
		{orders.ErrCatalogUnavailable, 503, "catalog_unavailable"},
		{errors.Join(context.DeadlineExceeded, orders.ErrOutcomeUnknown), 503, "outcome_unknown"},
		{context.DeadlineExceeded, 504, "deadline_exceeded"},
		{context.Canceled, 503, "request_canceled"},
		{errors.New("private driver error"), 500, "internal_error"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			const canary = "PRIVATE-CANARY"
			logs := captureLogs(t, slog.LevelInfo)
			calls := 0
			h := httpapi.New(createFunc(func(context.Context, orders.RequestKey, orders.CreateInput) (orders.Draft, error) {
				calls++
				return orders.Draft{ID: canary}, fmt.Errorf("%s: %w", canary, tc.err)
			}), grant(canary+"-buyer"), time.Second)
			w := httptest.NewRecorder()
			r := request(strings.Replace(validBody, "p1", canary+"-product", 1))
			r.Header.Set("Idempotency-Key", canary+"-key")
			h.ServeHTTP(w, r)
			detail := checkSafeProblem(t, w, logs, tc.status, tc.code, canary)
			if calls != 1 {
				t.Fatalf("unexpected calls=%d", calls)
			}
			if tc.code == "outcome_unknown" && !strings.Contains(detail, "same Idempotency-Key") {
				t.Errorf("missing same-key recovery: %s", detail)
			}
		})
	}
}

func TestCancellationDoesNotOverwriteCommitOutcome(t *testing.T) {
	for _, unknown := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		h := httpapi.New(createFunc(func(ctx context.Context, _ orders.RequestKey, _ orders.CreateInput) (orders.Draft, error) {
			cancel()
			if unknown {
				return orders.Draft{}, errors.Join(ctx.Err(), orders.ErrOutcomeUnknown)
			}
			return orders.Draft{ID: "confirmed"}, nil
		}), grant("buyer"), time.Second)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, request(validBody).WithContext(ctx))
		cancel()
		if unknown {
			checkProblem(t, w, 503, "outcome_unknown")
		} else if w.Code != 201 || !strings.Contains(w.Body.String(), "confirmed") {
			t.Fatalf("confirmed draft lost: %d %s", w.Code, w.Body)
		}
	}
}

func TestInvalidConfigurationCannotMount(t *testing.T) {
	for _, tc := range []struct {
		name      string
		svc       httpapi.Creator
		authorize httpapi.AuthorizeCreateOrReplay
		timeout   time.Duration
	}{
		{"missing service", nil, grant("buyer"), time.Second},
		{"missing authorization", noCreate(t), nil, time.Second},
		{"zero timeout", noCreate(t), grant("buyer"), 0},
		{"negative timeout", noCreate(t), grant("buyer"), -time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Error("mounted a route with invalid configuration")
				}
			}()
			_ = httpapi.New(tc.svc, tc.authorize, tc.timeout)
		})
	}
}

func TestSlowBodyOverHTTP(t *testing.T) {
	s := httptest.NewServer(httpapi.New(noCreate(t), grant("buyer"), 75*time.Millisecond))
	defer s.Close()
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(t.Context(), "tcp", s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}

	if _, err := io.WriteString(conn, "POST /orders HTTP/1.1\r\nHost: local\r\nContent-Type: application/json\r\nIdempotency-Key: slow\r\nContent-Length: 2\r\n\r\n{"); err != nil {
		t.Fatal(err)
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	var p struct{ Code string }
	if err := json.NewDecoder(res.Body).Decode(&p); err != nil || res.StatusCode != 408 || p.Code != "request_timeout" {
		t.Fatalf("slow body: %d %+v %v", res.StatusCode, p, err)
	}
}

func TestOperationTimeoutPreservesHTTP1Connection(t *testing.T) {
	h := httpapi.New(createFunc(func(ctx context.Context, key orders.RequestKey, _ orders.CreateInput) (orders.Draft, error) {
		if key.Key == "slow" {
			<-ctx.Done()
			return orders.Draft{}, ctx.Err()
		}
		return orders.Draft{ID: "ord_next"}, nil
	}), grant("buyer"), 100*time.Millisecond)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
		if r.Header.Get("Idempotency-Key") == "slow" {
			select {
			case <-r.Context().Done():
			case <-time.After(100 * time.Millisecond):
			}
		}
	}))
	defer s.Close()
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(t.Context(), "tcp", s.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	for _, tc := range []struct {
		key  string
		want int
	}{{"slow", 504}, {"next", 201}} {
		req := request(validBody)
		req.Header.Set("Idempotency-Key", tc.key)
		if err := req.Write(conn); err != nil {
			t.Fatal(err)
		}
		resp, err := http.ReadResponse(reader, req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil || resp.StatusCode != tc.want {
			t.Fatalf("%s: got %d %s, error %v, want %d", tc.key, resp.StatusCode, body, err, tc.want)
		}
	}
}

type brokenReply struct {
	*httptest.ResponseRecorder
	writes int
}

func (w *brokenReply) Write([]byte) (int, error) {
	w.writes++
	return 0, io.ErrClosedPipe
}

func TestLostReplyDoesNotRepeatCreate(t *testing.T) {
	calls := 0
	h := httpapi.New(createFunc(func(_ context.Context, _ orders.RequestKey, in orders.CreateInput) (orders.Draft, error) {
		calls++
		if in.ExpectedPriceMinor != 9223372036854775807 {
			t.Errorf("price lost precision: %d", in.ExpectedPriceMinor)
		}
		return orders.Draft{ID: "ord_existing", Status: "draft"}, nil
	}), grant("buyer"), time.Second)
	w := &brokenReply{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(w, request(strings.Replace(validBody, "0", "9223372036854775807", 1)))
	if calls != 1 || w.Code != 201 || w.writes != 1 {
		t.Errorf("calls=%d, status=%d, writes=%d", calls, w.Code, w.writes)
	}
}

func TestBodyDeadlineWithoutSocket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := request("")
		reader, writer := io.Pipe()
		defer func() { _ = writer.Close() }()
		r.Body, r.ContentLength = reader, -1
		w := httptest.NewRecorder()
		httpapi.New(noCreate(t), grant("buyer"), time.Second).ServeHTTP(w, r)
		checkProblem(t, w, 408, "request_timeout")
	})
}
