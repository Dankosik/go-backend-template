//go:build integration

package contract_test

import (
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	tea   = `{"product_id":"p1","expected_price_minor":1250,"currency":"RUB"}`
	free  = `{"product_id":"free","expected_price_minor":0,"currency":"RUB"}`
	stale = `{"product_id":"p1","expected_price_minor":1249,"currency":"RUB"}`
	usd   = `{"product_id":"p1","expected_price_minor":1250,"currency":"USD"}`
)

func TestOrdersReplay(t *testing.T) {
	post := ordersEndpoint(t, "application/json")
	key := rand.Text()
	first := post(key, tea).draft(t, "p1")
	reordered := `{ "currency":"RUB", "expected_price_minor":1250, "product_id":"p1" }`
	if got := post(key, reordered).draft(t, "p1"); got != first {
		t.Fatal("equivalent parameters changed the saved ID or snapshot")
	}
	for _, changed := range []string{
		`{"product_id":"free","expected_price_minor":1250,"currency":"RUB"}`, stale, usd,
	} {
		post(key, changed).problem(t, 409, "idempotency_conflict", key)
	}
	if got := post(key, tea).draft(t, "p1"); got != first {
		t.Fatal("a conflicting request replaced the saved result")
	}
	if got := post(rand.Text(), tea).draft(t, "p1"); got.id == first.id {
		t.Fatal("different keys returned the same draft")
	}
	post(rand.Text(), free).draft(t, "free")
}

func TestOrdersConcurrentReplay(t *testing.T) {
	post := ordersEndpoint(t, "application/json")
	key := rand.Text()
	var replies [2]reply
	var workers sync.WaitGroup
	start := make(chan struct{})
	for i := range replies {
		workers.Go(func() {
			<-start
			replies[i] = post(key, tea)
		})
	}
	close(start)
	workers.Wait()
	first := replies[0].draft(t, "p1")
	if second := replies[1].draft(t, "p1"); second != first {
		t.Fatal("concurrent requests returned different drafts")
	}
	if replay := post(key, tea).draft(t, "p1"); replay != first {
		t.Fatal("subsequent replay differs from the concurrent result")
	}
}

func TestOrdersRefusal(t *testing.T) {
	post := ordersEndpoint(t, "application/json")
	for _, tc := range []struct {
		name, body string
		status     int
		code       string
	}{
		{"missing_price", `{"product_id":"free","currency":"RUB"}`, 400, "invalid_request"},
		{"null_price", `{"product_id":"free","expected_price_minor":null,"currency":"RUB"}`, 400, "invalid_request"},
		{"negative_price", `{"product_id":"free","expected_price_minor":-1,"currency":"RUB"}`, 400, "invalid_request"},
		{"buyer_in_body", `{"buyer_id":"private-buyer","product_id":"p1","expected_price_minor":1250,"currency":"RUB"}`, 400, "invalid_request"},
		{"duplicate_field", `{"product_id":"free","product_id":"p1","expected_price_minor":1250,"currency":"RUB"}`, 400, "invalid_request"},
		{"two_documents", tea + free, 400, "invalid_request"},
		{"oversize", tea + strings.Repeat(" ", (16<<10)+1-len(tea)), 413, "body_too_large"},
		{"hidden", `{"product_id":"hidden","expected_price_minor":100,"currency":"RUB"}`, 404, "product_not_found"},
		{"missing", `{"product_id":"missing","expected_price_minor":100,"currency":"RUB"}`, 404, "product_not_found"},
		{"price", stale, 409, "price_changed"},
		{"currency", usd, 409, "price_changed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key := rand.Text()
			post(key, tc.body).problem(t, tc.status, tc.code, key)

			post(key, tea).draft(t, "p1")
		})
	}
	post("", tea).problem(t, 400, "invalid_request", "")
	key := rand.Text()
	plain := ordersEndpoint(t, "text/plain")
	plain(key, tea).problem(t, 415, "unsupported_media_type", key)
	post(key, free).draft(t, "free")
}

type reply struct {
	status int
	media  string
	body   []byte
	err    error
}

func ordersEndpoint(t *testing.T, media string) func(key, body string) reply {
	t.Helper()
	base := os.Getenv("ORDERS_URL")
	if base == "" {
		t.Fatal("set ORDERS_URL to the test Orders HTTP URL")
	}
	ctx := t.Context()
	client := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	return func(key, body string) reply {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/orders", strings.NewReader(body))
		if err != nil {
			return reply{err: err}
		}
		req.Header.Set("Content-Type", media)
		req.Header.Set("Idempotency-Key", key)
		res, err := client.Do(req)
		if err != nil {
			return reply{err: err}
		}
		defer func() { _ = res.Body.Close() }()
		if res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
			return reply{err: errors.New("missing no-store or nosniff on the wire")}
		}
		const limit = 64 << 10
		data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
		if len(data) > limit {
			err = errors.New("unexpected response over 64 KiB")
		}
		if err != nil {
			return reply{err: err}
		}
		contentType, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
		return reply{status: res.StatusCode, media: contentType, body: data, err: err}
	}
}

func (r reply) decode(t *testing.T, status int, media string, out any) {
	t.Helper()
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.status != status || r.media != media {
		t.Fatalf("got %d %q, want %d %q", r.status, r.media, status, media)
	}
	if err := json.Unmarshal(r.body, out, json.RejectUnknownMembers(true)); err != nil {
		t.Fatalf("invalid response JSON: %v", err)
	}
}

type saved struct{ id, title string }

func (r reply) draft(t *testing.T, product string) saved {
	t.Helper()
	var d struct {
		ID     string `json:"id"`
		Status string `json:"status"`
		Item   struct {
			ProductID string `json:"product_id"`
			Title     string `json:"title"`
			Price     *int64 `json:"unit_price_minor"`
			Currency  string `json:"currency"`
		} `json:"item"`
	}
	r.decode(t, 201, "application/json", &d)
	item := d.Item
	if strings.TrimSpace(d.ID) == "" || d.Status != "draft" || item.ProductID != product ||
		item.Currency != "RUB" || item.Price == nil {
		t.Fatalf("invalid draft or missing snapshot for %s", product)
	}
	if product == "free" {
		if *item.Price != 0 || item.Title != "Free" {
			t.Fatal("wrong snapshot for free product")
		}
	} else if want := os.Getenv("EXPECT_TITLE"); want != "" && item.Title != want {
		t.Fatalf("got %q, want %q for this version pair", item.Title, want)
	} else if *item.Price != 1250 || (item.Title != "Tea" && item.Title != "Tea 100 g") {
		t.Fatal("wrong tea price or title")
	}
	return saved{d.ID, item.Title}
}

func (r reply) problem(t *testing.T, status int, code, key string) {
	t.Helper()
	var p struct {
		Status int    `json:"status"`
		Type   string `json:"type"`
		Title  string `json:"title"`
		Code   string `json:"code"`
		Detail string `json:"detail"`
	}
	r.decode(t, status, "application/problem+json", &p)
	if p.Status != status || p.Code != code || p.Type != "about:blank" || p.Title != http.StatusText(status) || strings.TrimSpace(p.Detail) == "" {
		t.Fatalf("expected a problem document with status %d and code %q", status, code)
	}
	for _, marker := range []string{key, "private-buyer", "postgres://", "postgresql://", "sqlstate", "rpc error", "goroutine ", "bearer "} {
		if marker != "" && strings.Contains(strings.ToLower(p.Detail), strings.ToLower(marker)) {
			t.Fatal("problem detail exposed private or internal information")
		}
	}
}
