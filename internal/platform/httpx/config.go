package httpx

import (
	"time"

	"example.com/shop/internal/platform/server"
)

type Config struct {
	Addr    string
	Timeout time.Duration
}

func LoadConfig() (Config, error) {
	addr, err := server.Address("HTTP_ADDR", "127.0.0.1:8080")
	if err != nil {
		return Config{}, err
	}
	timeout, err := server.Timeout("REQUEST_TIMEOUT", 2*time.Second)
	if err != nil {
		return Config{}, err
	}
	return Config{Addr: addr, Timeout: timeout}, nil
}
