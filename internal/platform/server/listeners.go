package server

import (
	"context"
	"errors"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Transport is implemented by *grpc.Server and the HTTP server below.
// GracefulStop waits for handlers, Stop interrupts their connections.
type Transport interface {
	Serve(net.Listener) error
	GracefulStop()
	Stop()
}

// Listeners owns a public socket and a separate administrative HTTP server.
type Listeners struct {
	api, admin     net.Listener
	health, public Transport
	stopping       atomic.Bool
	serving        sync.WaitGroup
}

// Listen checks this service's schema before binding either socket. Call Serve
// once on success, then Drain to join both serving goroutines.
func Listen(startup context.Context, addr, adminAddr string, public Transport, check func(context.Context) error) (*Listeners, error) {
	if err := check(startup); err != nil {
		return nil, errors.New("service readiness check failed")
	}
	var lc net.ListenConfig
	api, err := lc.Listen(startup, "tcp", addr)
	if err != nil {
		return nil, errors.New("cannot bind API listener")
	}
	admin, err := lc.Listen(startup, "tcp", adminAddr)
	if err != nil {
		_ = api.Close()
		return nil, errors.New("cannot bind admin listener")
	}
	if err := startup.Err(); err != nil {
		_ = api.Close()
		_ = admin.Close()
		return nil, err
	}
	l := &Listeners{api: api, admin: admin, public: public}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 500*time.Millisecond)
		defer cancel()
		if l.stopping.Load() || check(ctx) != nil || ctx.Err() != nil || l.stopping.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	})
	l.health = NewHTTP(mux, time.Second)
	return l, nil
}

type httpTransport struct {
	*http.Server
	mu        sync.Mutex
	interrupt context.CancelFunc
	active    sync.WaitGroup
}

// NewHTTP sets finite header, body, response and idle budgets. net/http's raw
// diagnostics can contain request data or panic values, so never forward them.
func NewHTTP(handler http.Handler, timeout time.Duration) Transport {
	s := &httpTransport{Server: &http.Server{
		ReadHeaderTimeout: min(2*time.Second, timeout),
		ReadTimeout:       timeout,
		WriteTimeout:      timeout + time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}}
	s.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		if s.interrupt != nil {
			s.mu.Unlock()
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		s.active.Add(1)
		s.mu.Unlock()
		defer s.active.Done()
		handler.ServeHTTP(w, r)
	})
	return s
}

func (s *httpTransport) GracefulStop() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.mu.Lock()
	s.interrupt = cancel
	s.mu.Unlock()
	_ = s.Shutdown(ctx)
	// Close can unblock Shutdown while canceled handlers are still returning.
	s.active.Wait()
}

func (s *httpTransport) Stop() {
	// Closing sockets alone does not interrupt Shutdown's polling timer.
	s.mu.Lock()
	if s.interrupt != nil {
		s.interrupt()
	}
	s.mu.Unlock()
	_ = s.Close()
}

// Serve stops waiting on cancellation or either listener failing. Request
// contexts are independent so the signal does not interrupt accepted work.
func (l *Listeners) Serve(ctx context.Context) error {
	failed := make(chan error, 2)
	l.serving.Go(func() {
		_ = l.health.Serve(l.admin)
		failed <- errors.New("admin listener stopped unexpectedly")
	})
	l.serving.Go(func() {
		_ = l.public.Serve(l.api)
		failed <- errors.New("API listener stopped unexpectedly")
	})
	slog.Info("serving")
	defer l.stopping.Store(true)
	select {
	case <-ctx.Done():
		return nil
	case err := <-failed:
		return err
	}
}

// Drain closes admission and waits for active handlers. On a slow drain, force
// closes transports while the remaining fifth of the budget is used to join
// handlers and release dependencies. Must run inside Shutdown.
func (l *Listeners) Drain(ctx context.Context) error {
	end, _ := ctx.Deadline()
	var wg sync.WaitGroup
	done := make(chan struct{})
	wg.Go(l.public.GracefulStop)
	wg.Go(l.health.GracefulStop)
	go func() { wg.Wait(); l.serving.Wait(); close(done) }()
	timer := time.NewTimer(time.Until(end) * 4 / 5)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		l.health.Stop()
		l.public.Stop()
		<-done
		return errors.New("forced shutdown")
	}
}

// Shutdown bounds the entire process teardown, including calls such as
// pgxpool.Close that wait for every lease and cannot take a context.
// On deadline, main must exit immediately. Cleanup may still be running.
func Shutdown(timeout time.Duration, cleanup func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- cleanup(ctx) }()
	select {
	case err := <-done:
		if err == nil {
			return ctx.Err()
		}
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
