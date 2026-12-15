//go:build integration

package app_test

import (
	"bufio"
	"crypto/rand"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/pgtest"
	"example.com/shop/internal/platform/testkit"
	"example.com/shop/services/orders/internal/app"
)

func TestOrdersRunAdmissionAndReplay(t *testing.T) {
	ctx := pgtest.Context(t)
	pool := pgtest.OpenPool(t, ctx, pgtest.Config(t, "ORDERS_DATABASE_URL"))
	key := rand.Text()
	var id string
	err := pool.QueryRow(ctx, `INSERT INTO public.drafts
		(buyer_id, request_key, product_id, title, unit_price_minor, currency)
		VALUES ('demo-buyer', $1, 'p1', 'Tea', 1250, 'RUB') RETURNING id::text`, key).Scan(&id)
	if err != nil {
		t.Fatalf("seed replay: %T", err)
	}

	service := testkit.LocalApp(t, "HTTP_ADDR")
	t.Setenv("DATABASE_URL", os.Getenv("ORDERS_DATABASE_URL"))
	t.Setenv("CATALOG_TARGET", "127.0.0.1:1")
	t.Setenv("MAX_IN_FLIGHT", "1")
	t.Setenv("REQUEST_TIMEOUT", "8s")
	t.Setenv("CATALOG_TIMEOUT", "500ms")
	service.Start(t, app.Run)

	const body = `{"product_id":"p1","expected_price_minor":1250,"currency":"RUB"}`
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", service.API)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(8 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, err = fmt.Fprintf(conn, "POST /orders HTTP/1.1\r\nHost: %s\r\nExpect: 100-continue\r\n"+
		"Idempotency-Key: %s\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n", service.API, key, len(body))
	if err != nil {
		t.Fatal(err)
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusContinue {
		t.Fatalf("first request did not reach body read: %s", resp.Status)
	}

	check := func(resp *http.Response, status int, wantID, wantCode string) {
		t.Helper()
		var got struct {
			ID   string `json:"id"`
			Code string `json:"code"`
		}
		err := json.UnmarshalRead(resp.Body, &got)
		if err != nil || resp.StatusCode != status || got.ID != wantID || got.Code != wantCode {
			t.Fatalf("got %s %+v, %v, want %d id=%q code=%q", resp.Status, got, err, status, wantID, wantCode)
		}
	}
	client := &http.Client{Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	post := func(status int, wantID, wantCode string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+service.API+"/orders", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Idempotency-Key", key)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		check(resp, status, wantID, wantCode)
	}
	post(http.StatusServiceUnavailable, "", "overloaded")
	service.CheckHealth(t)
	if _, err := io.WriteString(conn, body); err != nil {
		t.Fatal(err)
	}
	resp, err = http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	check(resp, http.StatusCreated, id, "")
	post(http.StatusCreated, id, "")
}
