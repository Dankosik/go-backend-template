package server

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/felixge/httpsnoop"
)

func GuardHTTP(next http.Handler, maxInFlight int, fail func(http.ResponseWriter, *http.Request, int)) http.Handler {
	return NewAdmission(maxInFlight).GuardHTTP(next, fail)
}

func (a *Admission) GuardHTTP(next http.Handler, fail func(http.ResponseWriter, *http.Request, int)) http.Handler {
	if fail == nil {
		fail = func(w http.ResponseWriter, _ *http.Request, status int) {
			w.Header().Set("Cache-Control", "no-store")
			http.Error(w, http.StatusText(status), status)
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !a.TryAcquire() {
			SkipHTTP1BodyDrain(w, r)
			fail(w, r, http.StatusServiceUnavailable)
			return
		}
		defer a.Release()
		committed := false
		defer func() {
			switch recover() {
			case nil:
				return
			case http.ErrAbortHandler:
				panic(http.ErrAbortHandler)
			}
			slog.ErrorContext(r.Context(), "HTTP handler panicked")
			if committed {
				panic(http.ErrAbortHandler)
			}
			clear(w.Header())
			fail(w, r, http.StatusInternalServerError)
		}()
		next.ServeHTTP(trackCommit(w, &committed), r)
	})
}

func SkipHTTP1BodyDrain(w http.ResponseWriter, r *http.Request) {
	if r.ProtoMajor == 1 && r.ContentLength != 0 {
		w.Header().Set("Connection", "close")
		_ = http.NewResponseController(w).SetReadDeadline(time.Now())
	}
}

type controllerWriter struct{ http.ResponseWriter }

func (w controllerWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w controllerWriter) FlushError() error {
	return http.NewResponseController(w.ResponseWriter).Flush()
}

func exposeControllerMethods(w http.ResponseWriter) http.ResponseWriter {
	if _, ok := w.(httpsnoop.Unwrapper); !ok {
		return w
	}
	flusher, flush := w.(http.Flusher)
	_, flushError := w.(interface{ FlushError() error })
	hijacker, direct := w.(http.Hijacker)
	for current := w; hijacker == nil; {
		wrapper, ok := current.(httpsnoop.Unwrapper)
		if !ok {
			break
		}
		current = wrapper.Unwrap()
		hijacker, _ = current.(http.Hijacker)
	}
	if (flush || flushError) && (direct || hijacker == nil) {
		return w
	}
	if hijacker == nil {
		return controllerWriter{w}
	}
	if flush {
		return struct {
			controllerWriter
			http.Flusher
			http.Hijacker
		}{controllerWriter{w}, flusher, hijacker}
	}
	return struct {
		controllerWriter
		http.Hijacker
	}{controllerWriter{w}, hijacker}
}

func trackCommit(w http.ResponseWriter, committed *bool) http.ResponseWriter {
	var tracked http.ResponseWriter
	tracked = httpsnoop.Wrap(exposeControllerMethods(w), httpsnoop.Hooks{
		WriteHeader: func(next httpsnoop.WriteHeaderFunc) httpsnoop.WriteHeaderFunc {
			return func(code int) {
				next(code)
				if code == http.StatusSwitchingProtocols || code >= 200 {
					*committed = true
				}
			}
		},
		Write: func(next httpsnoop.WriteFunc) httpsnoop.WriteFunc {
			return func(p []byte) (int, error) {
				*committed = true
				return next(p)
			}
		},
		ReadFrom: func(httpsnoop.ReadFromFunc) httpsnoop.ReadFromFunc {
			return func(src io.Reader) (int64, error) {
				return io.Copy(struct{ io.Writer }{tracked}, src)
			}
		},
		Flush: func(next httpsnoop.FlushFunc) httpsnoop.FlushFunc {
			return func() {
				*committed = true
				next()
			}
		},
		FlushError: func(next httpsnoop.FlushErrorFunc) httpsnoop.FlushErrorFunc {
			return func() error {
				err := next()
				if !errors.Is(err, http.ErrNotSupported) {
					*committed = true
				}
				return err
			}
		},
		Hijack: func(next httpsnoop.HijackFunc) httpsnoop.HijackFunc {
			return func() (net.Conn, *bufio.ReadWriter, error) {
				conn, rw, err := next()
				if err == nil {
					*committed = true
				}
				return conn, rw, err
			}
		},
	})
	return tracked
}
