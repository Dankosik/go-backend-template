package server_test

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/logtest"
	"example.com/shop/internal/platform/server"
)

func TestMaxInFlight(t *testing.T) {
	t.Setenv("APP_ENV", "local")
	for raw, want := range map[string]int{"": 0, "1": 1, "010": 10, "1000000": 1_000_000} {
		t.Setenv("MAX_IN_FLIGHT", raw)
		got, err := server.Load(":8081")
		if err != nil || got.MaxInFlight != want {
			t.Errorf("limit %q: got %d, %v", raw, got.MaxInFlight, err)
		}
	}
	for _, raw := range []string{"0", "-1", "+1", " 1", "1.5", "1_000", "1000001", "4294967297", "SYNTHETIC-CANARY"} {
		t.Setenv("MAX_IN_FLIGHT", raw)
		if _, err := server.Load(":8081"); err == nil || !strings.Contains(err.Error(), "MAX_IN_FLIGHT") || strings.Contains(err.Error(), "SYNTHETIC-CANARY") {
			t.Errorf("expected safe rejection of limit %q", raw)
		}
	}
}

func TestGuardHTTPAbortsCommittedResponses(t *testing.T) {
	var logs bytes.Buffer
	logtest.SetDefault(t, slog.New(slog.NewTextHandler(&logs, nil)))
	const secret = "PRIVATE-CANARY"
	for name, action := range map[string]func(*testing.T, http.ResponseWriter){
		"abort":  func(*testing.T, http.ResponseWriter) { panic(http.ErrAbortHandler) },
		"switch": func(_ *testing.T, w http.ResponseWriter) { w.WriteHeader(http.StatusSwitchingProtocols) },
		"ok":     func(_ *testing.T, w http.ResponseWriter) { w.WriteHeader(http.StatusOK) },
		"header": func(_ *testing.T, w http.ResponseWriter) { w.WriteHeader(201) },
		"body": func(t *testing.T, w http.ResponseWriter) {
			if n, err := w.Write([]byte("partial")); err != nil || n != len("partial") {
				t.Errorf("Write = %d, %v", n, err)
			}
		},
		"string": func(t *testing.T, w http.ResponseWriter) {
			if n, err := io.WriteString(w, "partial"); err != nil || n != len("partial") {
				t.Errorf("WriteString = %d, %v", n, err)
			}
		},
		"flush": func(t *testing.T, w http.ResponseWriter) {
			flusher, ok := w.(http.Flusher)
			if !ok {
				t.Fatalf("response writer %T does not support flushing", w)
			}
			flusher.Flush()
		},
	} {
		t.Run(name, func(t *testing.T) {
			logs.Reset()
			h := server.GuardHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/retry" {
					w.WriteHeader(204)
					return
				}
				action(t, w)
				panic(secret)
			}), 1, nil)
			w := httptest.NewRecorder()
			func() {
				defer func() {
					if recover() != any(http.ErrAbortHandler) {
						t.Error("expected http.ErrAbortHandler")
					}
				}()
				h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
			}()
			if strings.Contains(w.Body.String(), "Internal Server Error") || strings.Contains(logs.String(), secret) {
				t.Fatal("partial response rewritten or panic disclosed")
			}
			if name == "abort" && logs.Len() != 0 || name != "abort" && !strings.Contains(logs.String(), "level=ERROR") {
				t.Errorf("unexpected panic log: %s", &logs)
			}
			retry := httptest.NewRecorder()
			h.ServeHTTP(retry, httptest.NewRequest("GET", "/retry", nil))
			if retry.Code != 204 {
				t.Fatal("abort leaked a slot")
			}
		})
	}
}

type deadlineWriter struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

type unwrapOnly struct{ http.ResponseWriter }

func (w unwrapOnly) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type hijackWriter struct {
	unwrapOnly
	conn net.Conn
}

func (w hijackWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.conn, nil, nil
}

func TestGuardControllerHijack(t *testing.T) {
	conn, peer := net.Pipe()
	defer func() { _ = conn.Close(); _ = peer.Close() }()
	rec := httptest.NewRecorder()
	w := hijackWriter{unwrapOnly{rec}, conn}
	withFlush := struct {
		unwrapOnly
		http.Flusher
	}{unwrapOnly{w}, rec}
	h := server.GuardHTTP(http.HandlerFunc(func(out http.ResponseWriter, _ *http.Request) {
		got, _, err := http.NewResponseController(out).Hijack()
		if got != conn || err != nil {
			t.Fatal("hijack failed")
		}
		panic("private")
	}), 1, nil)
	for _, writer := range []http.ResponseWriter{w, withFlush} {
		func() {
			defer func() {
				if recover() != any(http.ErrAbortHandler) || rec.Body.Len() != 0 {
					t.Error("attempted to write after a successful hijack")
				}
			}()
			h.ServeHTTP(writer, httptest.NewRequest("GET", "/", nil))
		}()
	}
}

func TestGuardControllerFlush(t *testing.T) {
	for _, wrapped := range []bool{false, true} {
		want := time.Now().Add(time.Second)
		rec := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
		var writer http.ResponseWriter = rec
		if wrapped {
			writer = unwrapOnly{rec}
		}
		h := server.GuardHTTP(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			controller := http.NewResponseController(w)
			if err := controller.SetReadDeadline(want); err != nil {
				t.Error(err)
			}
			if err := controller.Flush(); err != nil {
				t.Error(err)
			}
			panic("private")
		}), 1, nil)
		func() {
			defer func() {
				if recover() != any(http.ErrAbortHandler) || !rec.Flushed || !rec.deadline.Equal(want) || rec.Body.Len() != 0 {
					t.Errorf("lost deadline or rewrote a flushed response, wrapped=%t", wrapped)
				}
			}()
			h.ServeHTTP(writer, httptest.NewRequest("GET", "/", nil))
		}()
	}
}

func (w *deadlineWriter) ReadFrom(src io.Reader) (int64, error) {
	return io.Copy(w.ResponseRecorder, src)
}

func (w *deadlineWriter) SetReadDeadline(d time.Time) error {
	w.deadline = d
	return nil
}

func TestGuardHTTPUncommittedPanic(t *testing.T) {
	want := time.Now().Add(time.Second)
	w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder()}
	h := server.GuardHTTP(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := http.NewResponseController(w).SetReadDeadline(want); err != nil {
			t.Error(err)
		}
		w.Header().Set("Set-Cookie", "private")
		if _, ok := w.(io.ReaderFrom); !ok {
			t.Error("lost ReaderFrom")
		}
		if n, err := io.Copy(w, io.LimitReader(strings.NewReader(""), 1)); err != nil || n != 0 {
			t.Errorf("empty copy = %d, %v", n, err)
		}
		panic("private")
	}), 0, nil)
	h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if !w.deadline.Equal(want) || w.Code != 500 || w.Header().Get("Set-Cookie") != "" || strings.Contains(w.Body.String(), "private") {
		t.Fatal("lost read deadline or failed to replace uncommitted response")
	}
}

func TestGuardHTTPAdmission(t *testing.T) {
	for _, limit := range []int{0, 2} {
		var h http.Handler
		calls := 0
		h = server.GuardHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if calls < 3 {
				h.ServeHTTP(w, r)
			}
		}), limit, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		if limit == 0 && calls != 3 || limit == 2 && (calls != 2 || w.Code != 503) {
			t.Errorf("limit %d admitted %d requests, status %d", limit, calls, w.Code)
		}
	}
}

func TestOverloadRespondsBeforeRequestBodyCompletes(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	s := httptest.NewServer(server.GuardHTTP(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error("overloaded request reached handler")
			return
		}
		close(started)
		<-release
	}), 1, nil))
	t.Cleanup(s.Close)
	t.Cleanup(func() { close(release) })
	send := func(raw string) net.Conn {
		t.Helper()
		dialer := net.Dialer{Timeout: time.Second}
		c, err := dialer.DialContext(t.Context(), "tcp", s.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if err := c.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(c, raw); err != nil {
			t.Fatal(err)
		}
		return c
	}
	send("GET / HTTP/1.1\r\nHost: local\r\n\r\n")
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("first request did not start")
	}
	c := send("POST / HTTP/1.1\r\nHost: local\r\nTransfer-Encoding: chunked\r\n\r\n2\r\n{")
	reader := bufio.NewReader(c)
	res, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, readErr := io.Copy(io.Discard, res.Body)
	_ = res.Body.Close()
	if readErr != nil {
		t.Fatalf("incomplete overload response: %v", readErr)
	}
	if res.StatusCode != 503 || !res.Close {
		t.Fatal("expected 503 and connection close before the final chunk")
	}
	if _, err := reader.ReadByte(); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("connection remained open for the final chunk")
	}
}
