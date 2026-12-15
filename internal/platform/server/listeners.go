package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

type Transport interface {
	Serve(net.Listener) error
	GracefulStop()
	Stop()
}

type Listeners struct {
	api, admin     net.Listener
	health, public Transport
	stopping       atomic.Bool
	serving        sync.WaitGroup
}

func Listen(startup context.Context, addr, adminAddr string, public Transport, check func(context.Context) error) (*Listeners, error) {
	if public == nil {
		return nil, errors.New("API transport required")
	}
	l, err := ListenAdmin(startup, adminAddr, check)
	if err != nil {
		return nil, err
	}
	var lc net.ListenConfig
	l.api, err = lc.Listen(startup, "tcp", addr)
	if err != nil {
		_ = l.admin.Close()
		return nil, errors.New("cannot bind API listener")
	}
	if err := startup.Err(); err != nil {
		_ = l.api.Close()
		_ = l.admin.Close()
		return nil, err
	}
	l.public = public
	return l, nil
}

func ListenAdmin(startup context.Context, adminAddr string, check func(context.Context) error) (*Listeners, error) {
	if err := check(startup); err != nil {
		return nil, errors.New("service readiness check failed")
	}
	var lc net.ListenConfig
	admin, err := lc.Listen(startup, "tcp", adminAddr)
	if err != nil {
		return nil, errors.New("cannot bind admin listener")
	}
	if err := startup.Err(); err != nil {
		_ = admin.Close()
		return nil, err
	}
	l := &Listeners{admin: admin}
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
	if err := s.Shutdown(ctx); err != nil && !errors.Is(err, context.Canceled) {
		slog.Warn("HTTP listener shutdown failed")
	}

	s.active.Wait()
}

func (s *httpTransport) Stop() {
	s.mu.Lock()
	if s.interrupt != nil {
		s.interrupt()
	}
	s.mu.Unlock()
	_ = s.Close()
}

func (l *Listeners) Serve(ctx context.Context) error {
	failed := make(chan error, 2)
	l.serving.Go(func() {
		_ = l.health.Serve(l.admin)
		failed <- errors.New("admin listener stopped unexpectedly")
	})
	if l.public != nil {
		l.serving.Go(func() {
			_ = l.public.Serve(l.api)
			failed <- errors.New("API listener stopped unexpectedly")
		})
	}
	slog.Info("serving")
	defer l.stopping.Store(true)
	select {
	case <-ctx.Done():
		return nil
	case err := <-failed:
		return err
	}
}

func (l *Listeners) Drain(ctx context.Context) error {
	return l.drain(ctx, 0)
}

func (l *Listeners) drain(ctx context.Context, delay time.Duration) error {
	if ctx == nil {
		return errors.New("shutdown deadline required")
	}
	end, ok := ctx.Deadline()
	if !ok {
		return errors.New("shutdown deadline required")
	}
	l.stopping.Store(true)
	if delay > 0 {
		select {
		case <-time.After(delay):
		case <-ctx.Done():
		}
	}
	grace, cancel := context.WithTimeout(ctx, time.Until(end)*4/5)
	defer cancel()
	done := make(chan struct{})
	go func() {
		if l.public != nil {
			l.public.GracefulStop()
		}
		l.health.GracefulStop()
		l.serving.Wait()
		close(done)
	}()
	select {
	case <-done:
		if grace.Err() == nil {
			return nil
		}
	case <-grace.Done():
	}
	slog.Warn("forcing request shutdown")
	forced := make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		wg.Go(l.health.Stop)
		if l.public != nil {
			wg.Go(l.public.Stop)
		}
		wg.Wait()
		<-done
		close(forced)
	}()
	select {
	case <-forced:
		return errors.New("forced shutdown")
	case <-ctx.Done():
		return ctx.Err()
	}
}

type Step struct {
	Name string
	Run  func(context.Context) error
}

func (l *Listeners) DrainStep(delay time.Duration) Step {
	return Step{Name: "requests", Run: func(ctx context.Context) error {
		return l.drain(ctx, delay)
	}}
}

func Shutdown(timeout time.Duration, steps ...Step) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var result error
	for _, step := range steps {
		if step.Run == nil {
			continue
		}
		start := time.Now()
		done := make(chan error, 1)
		go func() { done <- step.Run(ctx) }()
		select {
		case err := <-done:
			if err != nil {
				result = errors.Join(result, err)
			}
		case <-ctx.Done():
		}
		if err := ctx.Err(); err != nil {
			return errors.Join(result, fmt.Errorf("shutdown timeout during %s after %s: %w", step.Name, time.Since(start), err))
		}
	}
	return result
}
