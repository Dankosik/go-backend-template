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
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func localOrders(t *testing.T) string {
	t.Helper()
	return loopbackOrders(t, "ORDERS_URL")
}

func loopbackOrders(t *testing.T, name string) string {
	t.Helper()
	base := required(t, name)
	if !regexp.MustCompile(`^http://127\.0\.0\.1:[0-9]+$`).MatchString(base) {
		t.Fatal("expected the loopback Orders port published by Compose")
	}
	return base
}

func checkOverlap(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	db := ordersDB(t, ctx, "orders_migrator")
	client := smokeClient(15 * time.Second)
	defer client.CloseIdleConnections()
	urls := [...]string{localOrders(t), loopbackOrders(t, "NEXT_ORDERS_URL")}
	if urls[0] == urls[1] {
		t.Fatal("expected separate Orders instances")
	}
	prefix := required(t, "SMOKE_PROJECT")
	saved := prefix + "-BeforeUpgrade"
	for _, url := range urls {
		post(ctx, client, url, saved, tea).checkSnapshot(t, ctx, db, saved, false)
	}

	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal("cannot start overlap transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "LOCK public.drafts IN SHARE MODE"); err != nil {
		t.Fatal("cannot hold both writers")
	}
	key := prefix + "-Overlap"
	var replies [len(urls)]reply
	var wg sync.WaitGroup
	first := make(chan struct{})
	var once sync.Once
	for i, url := range urls {
		wg.Go(func() {
			replies[i] = post(ctx, client, url, key, tea)
			once.Do(func() { close(first) })
		})
	}
	defer func() {
		cancel()
		wg.Wait()
	}()
	waitForInsert(t, ctx, tx, first, len(urls))
	if err := tx.Commit(ctx); err != nil {
		t.Fatal("cannot release both writers")
	}
	wg.Wait()
	replies[0].checkSnapshot(t, ctx, db, key, true)
	replies[1].checkSnapshot(t, ctx, db, key, false)
	t.Log("both Orders versions waited on INSERT and returned one stored draft")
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
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		if err := conn.Close(cleanup); err != nil {
			t.Errorf("closing Orders database: %T", err)
		} else if cleanup.Err() != nil {
			t.Error("Orders database close exceeded its budget")
		}
	})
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
