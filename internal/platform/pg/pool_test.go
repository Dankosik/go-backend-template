package pg

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"
)

const canary = "SYNTHETIC-CANARY"
const testDSN = "postgres://tester:" + canary + "@127.0.0.1/test?sslmode=disable"

func TestVerifiedPool(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for _, mode := range []string{"disable", "prefer", "require", "verify-ca"} {
		dsn := strings.Replace(testDSN, "disable", mode, 1)
		p, err := Open(ctx, Settings{DatabaseURL: dsn, MaxConns: 1}, false)
		assertRedacted(t, err)
		if p != nil || err == nil || !strings.Contains(err.Error(), "verified TLS required") {
			t.Fatalf("mode %s unexpectedly passed TLS policy: %v", mode, err)
		}
	}
	cfg, err := poolConfig("host=db1,db2 dbname=test sslmode=verify-full", 1)
	if err != nil || !verifiedTLS(cfg) || len(cfg.ConnConfig.Fallbacks) != 1 {
		t.Fatalf("valid multi-host policy rejected: %v", err)
	}
	cfg.ConnConfig.Fallbacks[0].TLSConfig = nil
	if verifiedTLS(cfg) {
		t.Fatal("insecure fallback accepted")
	}
}

func TestPoolConfig(t *testing.T) {
	for _, tc := range []struct {
		name, params string
		wantTimeout  time.Duration
	}{
		{"default", "", 5 * time.Second},
		{"shorter", "&connect_timeout=1", time.Second},
		{"longer", "&connect_timeout=500", 5 * time.Second},
		{"unlimited", "&connect_timeout=0", 5 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := poolConfig(testDSN+"&pool_max_conns=23"+tc.params, 7)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.MaxConns != 7 || cfg.ConnConfig.ConnectTimeout != tc.wantTimeout {
				t.Errorf("pool size = %d, connect timeout = %s; want 7, %s", cfg.MaxConns, cfg.ConnConfig.ConnectTimeout, tc.wantTimeout)
			}
			if cfg.ConnConfig.TLSConfig != nil {
				t.Error("TLS enabled despite explicit caller setting")
			}
		})
	}
}

func TestPoolConfigLimits(t *testing.T) {

	const dsn = testDSN + "&pool_max_conn_idle_time=0&pool_max_conn_lifetime=0"
	cfg, err := poolConfig(dsn, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConns != 1024 || cfg.MinConns != 0 || cfg.MinIdleConns != 0 {
		t.Errorf("pool max=%d min=%d min idle=%d, want 1024/0/0", cfg.MaxConns, cfg.MinConns, cfg.MinIdleConns)
	}
	if cfg.MaxConnIdleTime != 0 || cfg.MaxConnLifetime != 0 {
		t.Errorf("idle time=%s lifetime=%s, want zero for each", cfg.MaxConnIdleTime, cfg.MaxConnLifetime)
	}
}

func TestOpenRejectsInvalidConfig(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for _, tc := range []struct {
		name, dsn string
		maxConns  int32
	}{
		{"missing-dsn", " \t", 1},
		{"zero-max", testDSN, 0},
		{"negative-max", testDSN, -1},
		{"large-max", testDSN, 1025},
		{"parse-error", testDSN + "&pool_max_conns=" + canary, 2},
		{"negative-min", testDSN + "&pool_min_conns=-1", 1},
		{"large-min", testDSN + "&pool_min_conns=2", 1},
		{"negative-min-idle", testDSN + "&pool_min_idle_conns=-1", 1},
		{"large-min-idle", testDSN + "&pool_min_idle_conns=2", 1},
		{"zero-ticker", testDSN + "&pool_health_check_period=0", 1},
		{"negative-idle-time", testDSN + "&pool_max_conn_idle_time=-1s", 1},
		{"negative-lifetime", testDSN + "&pool_max_conn_lifetime=-1s", 1},
		{"negative-jitter", testDSN + "&pool_max_conn_lifetime_jitter=-1s", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {

			cfg, err := poolConfig(tc.dsn, tc.maxConns)
			if cfg != nil || err == nil {
				t.Fatal("invalid configuration accepted")
			}
			pool, err := Open(ctx, Settings{DatabaseURL: tc.dsn, MaxConns: tc.maxConns}, true)
			if pool != nil || err == nil {
				t.Fatal("expected nil pool and an error")
			}
			assertRedacted(t, err)
		})
	}
}

func TestBoundedStartupOnStalledDatabase(t *testing.T) {

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	dsn := "postgres://tester@" + listener.Addr().String() + "/test?connect_timeout=2&sslmode="
	for _, tc := range []struct {
		params              string
		local, wantDeadline bool
	}{
		{"disable", true, true},
		{"verify-full", false, true},
		{"disable&pool_min_conns=2", true, false},
		{"disable&pool_min_idle_conns=2", true, false},
	} {
		t.Run(tc.params, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			start := time.Now()
			p, err := Open(ctx, Settings{DatabaseURL: dsn + tc.params, MaxConns: 2}, tc.local)
			if p != nil || err == nil || time.Since(start) > time.Second {
				t.Fatalf("failed startup took %s: %v", time.Since(start), err)
			}
			if tc.wantDeadline && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal("expected ping to hit startup deadline")
			}
		})
	}
}

func TestOpenRequiresDeadline(t *testing.T) {
	pool, err := Open(context.Background(), Settings{DatabaseURL: testDSN, MaxConns: 1}, true)
	if pool != nil || err == nil || !strings.Contains(err.Error(), "deadline") {
		t.Fatal("missing deadline was not rejected")
	}
}

func TestOpenPreservesContextErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Unix(1, 0))
	defer stop()
	for _, ctx := range []context.Context{ctx, expired} {
		pool, err := Open(ctx, Settings{DatabaseURL: testDSN, MaxConns: 1}, true)
		if pool != nil || !errors.Is(err, ctx.Err()) {
			t.Errorf("expected nil pool and %v, got error %v", ctx.Err(), err)
		}
	}
}

func TestOpenDoesNotReturnUnreachablePool(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	dsn := fmt.Sprintf("host='%s' user=%s password=%s dbname=test sslmode=disable", t.TempDir(), canary, canary)
	pool, err := Open(ctx, Settings{DatabaseURL: dsn, MaxConns: 1}, true)
	if pool != nil || err == nil || !strings.Contains(err.Error(), "ping") {
		t.Fatal("expected startup ping to reject the pool")
	}
	assertRedacted(t, err)
}

func assertRedacted(t *testing.T, err error) {
	t.Helper()
	for ; err != nil; err = errors.Unwrap(err) {
		if strings.Contains(fmt.Sprintf("%v %+v %#v", err, err, err), canary) {
			t.Fatal("sensitive value in error")
		}
	}
}
