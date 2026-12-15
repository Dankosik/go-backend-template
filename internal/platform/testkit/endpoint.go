package testkit

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type JSONEndpoint struct {
	Handler            http.Handler
	Path, ValidRequest string
	Headers            http.Header
	BodyLimit          int
	Status             int
}

func CheckJSONEndpoint(t *testing.T, e JSONEndpoint) {
	t.Helper()
	if e.BodyLimit <= 0 || len(e.ValidRequest) > e.BodyLimit || !json.Valid([]byte(e.ValidRequest)) {
		t.Fatal("invalid JSON endpoint fixture")
	}
	fields := strings.TrimSpace(e.ValidRequest)
	if !strings.HasPrefix(fields, "{") || !strings.HasSuffix(fields, "}") || len(fields)*2 > e.BodyLimit {
		t.Fatal("expected a small JSON object with fields")
	}
	duplicate := fields[:len(fields)-1] + "," + fields[1:]
	for _, tc := range []struct {
		name, method, path, media, body string
		want                            int
	}{
		{"accepted", "POST", e.Path, "application/json", e.ValidRequest, e.Status},
		{"exact limit", "POST", e.Path, "application/json; charset=utf-8", e.ValidRequest + strings.Repeat(" ", e.BodyLimit-len(e.ValidRequest)), e.Status},
		{"unknown field", "POST", e.Path, "application/json", strings.Replace(e.ValidRequest, "{", `{"unexpected":true,`, 1), 400},
		{"duplicate field", "POST", e.Path, "application/json", duplicate, 400},
		{"multiple documents", "POST", e.Path, "application/json", e.ValidRequest + "{}", 400},
		{"size", "POST", e.Path, "application/json", strings.Repeat("x", e.BodyLimit+1), 413},
		{"media type", "POST", e.Path, "text/plain", e.ValidRequest, 415},
		{"route", "POST", e.Path + "/missing", "application/json", e.ValidRequest, 404},
		{"method", "DELETE", e.Path, "application/json", e.ValidRequest, 405},
		{"canceled", "POST", e.Path, "application/json", e.ValidRequest, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.name == "canceled" {
				cancel()
			}
			req := httptest.NewRequestWithContext(ctx, tc.method, tc.path, strings.NewReader(tc.body))
			if e.Headers != nil {
				req.Header = e.Headers.Clone()
			}
			req.Header.Set("Content-Type", tc.media)
			if tc.name == "size" {
				req.ContentLength = -1
			}
			w := httptest.NewRecorder()
			e.Handler.ServeHTTP(w, req)
			if w.Code != tc.want {
				t.Fatalf("HTTP %d, want %d", w.Code, tc.want)
			}
			if tc.want >= 400 {
				var problem struct {
					Status int
					Code   string
				}
				if w.Header().Get("Content-Type") != "application/problem+json" || json.Unmarshal(w.Body.Bytes(), &problem) != nil || problem.Status != tc.want || problem.Code == "" {
					t.Fatal("expected a problem response")
				}
			} else if tc.want != 204 && (w.Header().Get("Content-Type") != "application/json" || !json.Valid(w.Body.Bytes())) {
				t.Fatal("expected JSON response")
			}
		})
	}
}
