//go:build smoke

package smoke_test

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func checkShutdown(t *testing.T) {
	scenario := required(t, "SMOKE_SHUTDOWN")
	switch scenario {
	case "drain", "forced", "runtime":
	default:
		t.Fatal("unknown shutdown scenario")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	docker := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %s: %v", args[0], err)
		}
		return strings.TrimSpace(string(out))
	}
	project := required(t, "SMOKE_PROJECT")
	container := required(t, "ORDERS_CONTAINER")
	if !regexp.MustCompile(`^gbt-[0-9a-f]{16}$`).MatchString(project) || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(container) {
		t.Fatal("expected a disposable Compose project and full Orders container ID")
	}
	const identity = `{{index .Config.Labels "com.docker.compose.project"}} {{index .Config.Labels "com.docker.compose.service"}} {{.Image}}`
	if docker("inspect", "--format", identity, container) != project+" orders "+required(t, "ORDERS_IMAGE") {
		t.Fatal("Orders container does not match the test project and built image")
	}
	base := localOrders(t)
	if "http://"+docker("port", container, "8080/tcp") != base {
		t.Fatal("Orders URL does not match the test container")
	}
	t.Logf("SIGTERM during blocked INSERT (%s)", scenario)
	client := smokeClient(20 * time.Second)
	client.Transport = &http.Transport{DisableKeepAlives: true}
	db := ordersDB(t, ctx, "orders_migrator")
	if scenario == "forced" {
		key := project + "-drain"
		post(ctx, client, base, key, tea).checkSnapshot(t, ctx, db, key, false)
	}
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal("cannot start lock transaction")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "LOCK public.drafts IN SHARE MODE"); err != nil {
		t.Fatal("cannot lock drafts")
	}
	key := project + "-" + scenario
	request, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	var res reply
	go func() {
		defer close(done)
		res = post(request, client, base, key, tea)
	}()
	defer func() {
		stop()
		<-done
	}()
	waitForInsert(t, ctx, tx, done, 1)
	if scenario == "runtime" {
		probe, cancel := context.WithTimeout(ctx, 3*time.Second)
		second := post(probe, client, base, key+"-refused", tea)
		cancel()
		var problem struct {
			Code string `json:"code"`
		}
		if second.err != nil || second.status != http.StatusServiceUnavailable || json.Unmarshal(second.body, &problem) != nil || problem.Code != "overloaded" {
			t.Fatalf("expected 503 overloaded while the first INSERT was blocked, got %d, %v", second.status, second.err)
		}
	}
	docker("kill", "--signal", "TERM", container)
	waitForListenerClose(t, ctx, client, base)
	select {
	case <-done:
		t.Fatal("in-flight request ended before listener closure")
	default:
	}
	if scenario != "forced" {
		if err := tx.Commit(ctx); err != nil {
			t.Fatal("cannot release draft lock")
		}
	}
	exit := docker("wait", container)
	<-done
	if scenario != "forced" {
		if exit != "0" {
			t.Fatalf("drained process exited with %s", exit)
		}
		res.checkSnapshot(t, ctx, db, key, true)
		return
	}
	if res.status != 0 || !disconnected(res.err) {
		t.Fatalf("expected a lost response during forced shutdown, got %d, %v", res.status, res.err)
	}
	if exit != "1" || !strings.Contains(docker("logs", container), "forced shutdown") {
		t.Fatalf("expected forced shutdown and exit 1, got exit %s", exit)
	}
}

func waitForInsert(t *testing.T, ctx context.Context, tx pgx.Tx, done <-chan struct{}, writers int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for blocked INSERT")
		case <-done:
			t.Fatal("POST completed before the INSERT blocked")
		case <-ticker.C:
			var blocked bool
			err := tx.QueryRow(ctx, `
				SELECT count(DISTINCT pid) = $1 FROM pg_locks WHERE relation = 'public.drafts'::regclass
					AND mode = 'RowExclusiveLock' AND NOT granted
					AND pg_backend_pid() = ANY(pg_blocking_pids(pid))`, writers).Scan(&blocked)
			if err != nil {
				t.Fatal("cannot check blocked INSERT")
			}
			if blocked {
				return
			}
		}
	}
}

func waitForListenerClose(t *testing.T, ctx context.Context, client *http.Client, base string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	for {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/orders", nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := client.Do(req)
		if disconnected(err) || errors.Is(err, syscall.ECONNREFUSED) {
			return
		}
		if err != nil {
			t.Fatalf("checking Orders listener: %v", err)
		}
		_ = res.Body.Close()
		time.Sleep(25 * time.Millisecond)
	}
}

func disconnected(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET)
}
