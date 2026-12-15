//go:build smoke

package smoke_test

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func localOrders(t *testing.T) string {
	t.Helper()
	base := required(t, "ORDERS_URL")
	if !regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+$`).MatchString(base) {
		t.Fatal("expected the loopback Orders port published by Compose")
	}
	return base
}

func ordersDB(t *testing.T, ctx context.Context, role string) *pgx.Conn {
	t.Helper()
	port, err := strconv.ParseUint(required(t, "DB_PORT"), 10, 16)
	if err != nil || port == 0 {
		t.Fatal("invalid DB_PORT")
	}
	conn, err := pgx.Connect(ctx, fmt.Sprintf("postgres://%[1]s:%[1]s@127.0.0.1:%[2]d/orders?sslmode=disable", role, port))
	if err != nil {
		t.Fatalf("connecting to Orders database: %T", err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func checkMatrixDrafts(t *testing.T) {
	names := strings.Fields(required(t, "MATRIX_DRAFTS"))
	if len(names) == 0 {
		t.Fatal("expected at least one tracked draft")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	db := ordersDB(t, ctx, "orders_app")
	base := localOrders(t)
	client := smokeClient(5 * time.Second)
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			key := required(t, "SMOKE_PROJECT") + "-" + name
			draft := post(ctx, client, base, key, tea)
			const stale = `{"product_id":"p1","expected_price_minor":1249,"currency":"RUB"}`
			res := post(ctx, client, base, key, stale)
			var problem struct {
				Code string `json:"code"`
			}
			if res.err != nil || res.status != http.StatusConflict || json.Unmarshal(res.body, &problem) != nil || problem.Code != "idempotency_conflict" {
				t.Fatalf("conflicting replay returned %d, %v", res.status, res.err)
			}
			draft.checkSnapshot(t, ctx, db, key, name == os.Getenv("MATRIX_NEW_DRAFT"))
		})
	}
}

func (r reply) checkSnapshot(t *testing.T, ctx context.Context, db *pgx.Conn, key string, create bool) {
	t.Helper()
	id, _ := r.created(t)
	var count int
	var storedID, item string
	err := db.QueryRow(ctx, `
		SELECT count(*) OVER (), id::text, json_build_array(product_id, title, unit_price_minor, currency)::text
		FROM public.drafts WHERE buyer_id = 'demo-buyer' AND request_key = $1`, key).Scan(&count, &storedID, &item)
	if err != nil || count != 1 || storedID != id {
		t.Fatalf("expected one matching saved draft, got %d rows, %T", count, err)
	}
	file := filepath.Join(required(t, "SMOKE_STATE"), filepath.Base(key))
	current := append([]byte(item+"\n"), r.body...)
	if create {
		if err := os.WriteFile(file, current, 0600); err != nil {
			t.Fatal("could not save draft snapshot")
		}
		return
	}
	saved, err := os.ReadFile(file)
	if err != nil || !bytes.Equal(saved, current) {
		t.Fatal("HTTP response or persisted draft changed on replay")
	}
}
