//go:build smoke

package smoke_test

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestServices(t *testing.T) {
	catalogAdmin := required(t, "CATALOG_ADMIN_URL")
	ordersAdmin := required(t, "ORDERS_ADMIN_URL")
	orders := required(t, "ORDERS_URL")
	client := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	for _, base := range []string{catalogAdmin, ordersAdmin} {
		for _, path := range []string{"/livez", "/readyz"} {
			res, err := client.Get(base + path)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			if res.StatusCode != http.StatusOK {
				t.Fatalf("GET %s%s returned %s", base, path, res.Status)
			}
		}
	}

	key := os.Getenv("SMOKE_KEY")
	if key == "" {
		key = rand.Text()
	}
	first, snapshot := order(t, client, orders, key)
	if id, replay := order(t, client, orders, key); id != first || replay != snapshot {
		t.Fatal("order response changed on replay")
	}
	fmt.Printf("SMOKE_ID=%s\n", first)
	fmt.Printf("SMOKE_SNAPSHOT=%x\n", snapshot)
}

func required(t *testing.T, name string) string {
	t.Helper()
	value := os.Getenv(name)
	if value == "" {
		t.Fatalf("%s is required", name)
	}
	return value
}

func order(t *testing.T, client *http.Client, base, key string) (string, [sha256.Size]byte) {
	t.Helper()
	const body = `{"product_id":"p1","expected_price_minor":1250,"currency":"RUB"}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/orders", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("POST /orders returned %s", res.Status)
	}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		t.Fatal(err)
	}
	var draft struct {
		ID string `json:"id"`
	}
	if len(data) > limit || json.Unmarshal(data, &draft) != nil || strings.TrimSpace(draft.ID) == "" {
		t.Fatal("expected a JSON order with a nonempty ID")
	}
	return draft.ID, sha256.Sum256(data)
}
