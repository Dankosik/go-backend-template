//go:build smoke

package smoke_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestServices(t *testing.T) {
	switch os.Getenv("SMOKE_PHASE") {
	case "overlap":
		t.Run("overlap", checkOverlap)
		return
	case "shutdown":
		t.Run("shutdown", checkShutdown)
		return
	case "telemetry":
		t.Run("telemetry", checkTelemetry)
		return
	case "runtime":
		t.Run("runtime", checkRuntime)
		return
	case "drafts":
		t.Run("drafts", checkMatrixDrafts)
		return
	case "pair":
		t.Run("drafts", checkMatrixDrafts)
	case "", "services":
	default:
		t.Fatal("unknown SMOKE_PHASE")
	}
	catalogAdmin := required(t, "CATALOG_ADMIN_URL")
	ordersAdmin := required(t, "ORDERS_ADMIN_URL")
	orders := required(t, "ORDERS_URL")
	client := smokeClient(5 * time.Second)
	for _, base := range []string{catalogAdmin, ordersAdmin} {
		for _, path := range []string{"/livez", "/readyz"} {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := client.Do(req)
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

func smokeClient(timeout time.Duration) *http.Client {
	return &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

const tea = `{"product_id":"p1","expected_price_minor":1250,"currency":"RUB"}`

type reply struct {
	status int
	body   []byte
	err    error
}

func post(ctx context.Context, client *http.Client, base, key, body string) reply {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/orders", strings.NewReader(body))
	if err != nil {
		return reply{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", key)
	req.Header.Set("X-Buyer-ID", "untrusted-header-"+rand.Text())
	req.URL.RawQuery = "buyer_id=untrusted-query-" + rand.Text()
	res, err := client.Do(req)
	if err != nil {
		return reply{err: err}
	}
	defer func() { _ = res.Body.Close() }()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if len(data) > limit {
		err = errors.New("POST /orders response exceeded 64 KiB")
	}
	return reply{status: res.StatusCode, body: data, err: err}
}

func order(t *testing.T, client *http.Client, base, key string) (string, [sha256.Size]byte) {
	t.Helper()
	return post(t.Context(), client, base, key, tea).created(t)
}

func (r reply) created(t *testing.T) (string, [sha256.Size]byte) {
	t.Helper()
	if r.err != nil || r.status != http.StatusCreated {
		t.Fatalf("POST /orders returned %d, %v", r.status, r.err)
	}
	var draft struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(r.body, &draft) != nil || strings.TrimSpace(draft.ID) == "" {
		t.Fatal("expected a JSON order with a nonempty ID")
	}
	return draft.ID, sha256.Sum256(r.body)
}
