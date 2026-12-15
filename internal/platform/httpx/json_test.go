package httpx_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/httpx"
	"example.com/shop/internal/platform/logtest"
)

func TestJSONAtLimitAndOnOverflow(t *testing.T) {
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"x":1}`, 200},
		{`{"x":1} `, 413},
		{`{"y":1}`, 400},
		{`{}{}`, 400},
	} {
		r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json; charset=UTF-8")
		if tc.status == 413 {
			r.ContentLength = -1
		}
		w := httptest.NewRecorder()
		var input struct {
			X int `json:"x"`
		}
		ok := httpx.ReadJSON(r.Context(), w, r, 7, &input, "invalid")
		if ok != (tc.status == 200) || w.Code != tc.status || ok && input.X != 1 {
			t.Errorf("%s returned %d, accepted=%t, want %d", tc.body, w.Code, ok, tc.status)
		}
	}
}

func TestProblemSeverity(t *testing.T) {
	var logs bytes.Buffer
	logtest.SetDefault(t, slog.New(slog.NewJSONHandler(&logs, nil)))
	for _, tc := range []struct {
		status int
		level  string
	}{{400, "INFO"}, {500, "ERROR"}, {503, "WARN"}} {
		logs.Reset()
		httpx.Problem(t.Context(), httptest.NewRecorder(), tc.status, "rejected", "private detail")
		var event struct{ Level string }
		if json.Unmarshal(logs.Bytes(), &event) != nil || event.Level != tc.level || strings.Contains(logs.String(), "private") {
			t.Errorf("unexpected event for %d: %s", tc.status, &logs)
		}
	}
}

func TestReadJSONRejectsHeadersAndKnownSizeBeforeRead(t *testing.T) {
	for _, tc := range []struct {
		name, mediaType string
		encoding        []string
		status          int
		detail          string
	}{
		{"duplicate encoding", "application/json", []string{"identity", "identity"}, 415, "Send uncompressed UTF-8 application/json."},
		{"extra parameter", "application/json; compact=yes", nil, 415, "Send uncompressed UTF-8 application/json."},
		{"oversized", "application/json", nil, 413, "Limit the request body to 3 bytes."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := strings.NewReader("private")
			r := httptest.NewRequest(http.MethodPost, "/", body)
			r.Header.Set("Content-Type", tc.mediaType)
			r.Header["Content-Encoding"] = tc.encoding
			w := httptest.NewRecorder()
			if httpx.ReadJSON(r.Context(), w, r, 3, &struct{}{}, "invalid") || body.Len() != len("private") {
				t.Fatal("body was read or accepted")
			}
			var problem struct{ Detail string }
			if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil || w.Code != tc.status || problem.Detail != tc.detail {
				t.Fatalf("got %d %s", w.Code, w.Body)
			}
		})
	}
}

func TestWriteJSONFailureLeavesResponseUncommitted(t *testing.T) {
	w := httptest.NewRecorder()
	err := httpx.WriteJSON(t.Context(), w, 201, "private\xff", "created")
	if err == nil || strings.Contains(err.Error(), "private") || len(w.Header()) != 0 || w.Body.Len() != 0 {
		t.Fatalf("unsafe encoding failure: status=%d, body=%s, error=%v", w.Code, w.Body, err)
	}
	httpx.OperationError(t.Context(), w, err)
	if w.Code != 500 || w.Header().Get("Content-Type") != "application/problem+json" || strings.Contains(w.Body.String(), "private") {
		t.Fatalf("cannot recover with safe problem: %d %s", w.Code, w.Body)
	}
}

type deadlineFailure struct{ *httptest.ResponseRecorder }

func (deadlineFailure) SetReadDeadline(time.Time) error { return errors.New("private") }

func TestDeadlineFailureSkipsHandler(t *testing.T) {
	w := deadlineFailure{httptest.NewRecorder()}
	h := httpx.WithTimeout(time.Second, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("ran handler without a read deadline")
	}))
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/", nil))
	if w.Code != 500 || strings.Contains(w.Body.String(), "private") {
		t.Fatalf("unsafe deadline failure: %d %s", w.Code, w.Body)
	}
}
