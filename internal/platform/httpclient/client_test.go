package httpclient_test

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"example.com/shop/internal/platform/httpclient"
)

func clientWithTimeout(t *testing.T, timeout time.Duration) *http.Client {
	t.Helper()
	client, err := httpclient.New(timeout)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.CloseIdleConnections)
	if client.Timeout != timeout {
		t.Fatalf("client timeout = %v, want %v", client.Timeout, timeout)
	}
	return client
}

func TestClientTimeoutRange(t *testing.T) {
	for _, timeout := range []time.Duration{-time.Nanosecond, 0, 5*time.Minute + time.Nanosecond} {
		if client, err := httpclient.New(timeout); client != nil || err == nil {
			t.Errorf("accepted timeout %v", timeout)
		}
	}
	clientWithTimeout(t, 5*time.Minute)
}

func TestClientDoesNotFollowRedirectsAndClosesIdleConnections(t *testing.T) {
	closed := make(chan struct{}, 1)
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			t.Error("followed redirect")
		}
		w.Header().Set("Location", "/private")
		w.WriteHeader(http.StatusTemporaryRedirect)
		_, _ = io.WriteString(w, "moved")
	}))
	s.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateClosed {
			select {
			case closed <- struct{}{}:
			default:
			}
		}
	}
	s.Start()
	defer s.Close()
	client := clientWithTimeout(t, 3*time.Second)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	status, data, err := httpclient.Do(client, req, 64)
	if err != nil || status != http.StatusTemporaryRedirect || string(data) != "moved" {
		t.Fatalf("redirect: status=%d data=%q, error=%v", status, data, err)
	}
	client.CloseIdleConnections()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("idle connection remained open")
	}
}

func TestClientRejectsUntrustedCertificate(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("sent a request to an untrusted peer")
	}))
	defer s.Close()
	client := clientWithTimeout(t, 5*time.Second)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("accepted untrusted certificate")
	}
	var verification *tls.CertificateVerificationError
	if !errors.As(err, &verification) {
		t.Fatalf("expected a certificate verification error, got %v", err)
	}
}

func TestClientInterruptsStalledBody(t *testing.T) {
	for _, tc := range []struct {
		name    string
		timeout time.Duration
		want    error
	}{
		{"client timeout", 500 * time.Millisecond, context.DeadlineExceeded},
		{"caller canceled", 5 * time.Second, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			release := make(chan struct{})
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, "partial")
				if err := http.NewResponseController(w).Flush(); err != nil {
					t.Error(err)
				}
				select {
				case <-r.Context().Done():
				case <-release:
				}
			}))
			defer s.Close()
			defer close(release)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := clientWithTimeout(t, tc.timeout).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			if errors.Is(tc.want, context.Canceled) {
				cancel()
			}
			_, err = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if !errors.Is(err, tc.want) {
				t.Fatalf("interrupted response: error=%v, want %v", err, tc.want)
			}
		})
	}
}
