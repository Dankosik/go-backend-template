package httpclient

import (
	"context"
	"errors"
	"net/http"
	"time"

	"example.com/shop/internal/platform/bootstrap"
	"example.com/shop/internal/platform/server"
)

func Connect(app *bootstrap.App, timeout time.Duration) (*http.Client, error) {
	if app == nil {
		return nil, errors.New("HTTP client requires an application")
	}
	client, err := New(timeout)
	if err != nil {
		return nil, err
	}
	app.OnShutdown(server.Step{Name: "HTTP client", Run: func(context.Context) error { client.CloseIdleConnections(); return nil }})
	return client, nil
}
