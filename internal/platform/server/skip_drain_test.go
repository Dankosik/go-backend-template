package server_test

import (
	"net/http/httptest"
	"testing"
	"time"

	"example.com/shop/internal/platform/server"
)

func TestSkipHTTP1BodyDrain(t *testing.T) {
	for _, tc := range []struct {
		proto  int
		length int64
		skip   bool
	}{
		{1, 0, false},
		{1, 2, true},
		{1, -1, true},
		{2, 2, false},
		{2, -1, false},
	} {
		r := httptest.NewRequest("POST", "/", nil)
		r.ProtoMajor, r.ContentLength = tc.proto, tc.length
		initial := time.Now().Add(time.Minute)
		w := &deadlineWriter{ResponseRecorder: httptest.NewRecorder(), deadline: initial}
		server.SkipHTTP1BodyDrain(unwrapOnly{w}, r)
		connection := w.Header().Get("Connection")
		if tc.skip {
			if connection != "close" || w.deadline.IsZero() || w.deadline.After(time.Now()) {
				t.Errorf("HTTP/%d length %d: missing close or immediate deadline", tc.proto, tc.length)
			}
		} else if connection != "" || !w.deadline.Equal(initial) {
			t.Errorf("HTTP/%d length %d: connection or deadline changed", tc.proto, tc.length)
		}
	}
}
