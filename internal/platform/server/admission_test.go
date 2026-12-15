package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"example.com/shop/internal/platform/server"
)

func TestAdmissionSaturatedTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := server.NewAdmission(2)
		check := func(active int, rejected int64, saturated, elapsed time.Duration) {
			t.Helper()
			want := server.AdmissionSnapshot{Active: active, Limit: 2, Rejected: rejected, Saturated: saturated, Elapsed: elapsed}
			if got := a.Snapshot(); got != want {
				t.Fatalf("snapshot = %+v, want %+v", got, want)
			}
		}
		check(0, 0, 0, 0)
		if !a.TryAcquire() {
			t.Fatal("first admission failed")
		}
		time.Sleep(time.Second)
		check(1, 0, 0, time.Second)
		if !a.TryAcquire() {
			t.Fatal("second admission failed")
		}
		time.Sleep(2 * time.Second)
		check(2, 0, 2*time.Second, 3*time.Second)
		if a.TryAcquire() {
			t.Fatal("exceeded limit")
		}
		time.Sleep(time.Second)
		check(2, 1, 3*time.Second, 4*time.Second)
		a.Release()
		time.Sleep(3 * time.Second)
		check(1, 1, 3*time.Second, 7*time.Second)
		if !a.TryAcquire() {
			t.Fatal("released slot unavailable")
		}
		time.Sleep(250 * time.Millisecond)
		a.Release()
		a.Release()
		check(0, 1, 3250*time.Millisecond, 7250*time.Millisecond)
	})
}

func TestConcurrentAdmission(t *testing.T) {
	const requests = 32
	for _, limit := range []int{0, 5} {
		synctest.Test(t, func(t *testing.T) {
			a := server.NewAdmission(limit)
			release := make(chan struct{})
			for range requests {
				go func() {
					if a.TryAcquire() {
						defer a.Release()
						<-release
					}
				}()
			}
			synctest.Wait()
			time.Sleep(time.Second)
			during := a.Snapshot()
			close(release)
			synctest.Wait()
			active, saturated := limit, time.Second
			if limit == 0 {
				active, saturated = requests, 0
			}
			want := server.AdmissionSnapshot{Active: active, Limit: limit, Rejected: int64(requests - active), Saturated: saturated, Elapsed: time.Second}
			if during != want {
				t.Errorf("during contention: %+v, want %+v", during, want)
			}
			want.Active = 0
			if after := a.Snapshot(); after != want {
				t.Errorf("after release: %+v, want %+v", after, want)
			}
		})
	}
}

func TestGuardHTTPHoldsAdmissionUntilReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := server.NewAdmission(1)
		release := make(chan struct{})
		h := a.GuardHTTP(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			<-release
		}), nil)
		ctx, cancel := context.WithCancel(t.Context())
		go h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil))
		synctest.Wait()
		cancel()
		synctest.Wait()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		during := a.Snapshot()
		close(release)
		synctest.Wait()
		if w.Code != http.StatusServiceUnavailable || during.Active != 1 || during.Rejected != 1 {
			t.Fatalf("after cancellation: HTTP %d, %+v", w.Code, during)
		}
		if s := a.Snapshot(); s.Active != 0 || s.Rejected != 1 {
			t.Fatalf("after return: %+v", s)
		}
	})
}
