package httpclient_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/httpclient"
)

type replayBody struct {
	io.Reader
	closes int
}

func (b *replayBody) Close() error {
	b.closes++
	return nil
}

func TestRejectedRedirectClosesReplay(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			t.Error("replayed a request at the redirect destination")
		}
		w.Header().Set("Location", "/again")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}))
	defer server.Close()
	client, err := httpclient.New(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL, strings.NewReader("data"))
	if err != nil {
		t.Fatal(err)
	}
	var body *replayBody
	req.GetBody = func() (io.ReadCloser, error) {
		body = &replayBody{Reader: strings.NewReader("data")}
		return body, nil
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect || body != nil && body.closes != 1 {
		t.Fatalf("unexpected redirect or unclosed replay, status %d", resp.StatusCode)
	}
}
