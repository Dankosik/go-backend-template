// Package server owns the process settings, health checks and shutdown
// policy shared by the Catalog and Orders listeners.
package server

import (
	"cmp"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

// Settings covers only values used by both processes. Deployment metadata
// (including Version) is trusted. Never log the entire struct.
type Settings struct {
	Local                           bool
	Version                         string
	Level                           slog.Level
	AdminAddr                       string
	StartupTimeout, ShutdownTimeout time.Duration
	DatabaseURL                     string
	MaxConns                        int32
	Collector                       string
}

// Load reads process-wide settings. Service-specific addresses, credentials
// and request budgets belong in each app package.
func Load(defaultAdmin string) (Settings, error) {
	var s Settings
	s.Version = cmp.Or(os.Getenv("SERVICE_VERSION"), "dev")
	switch os.Getenv("APP_ENV") {
	case "local":
		s.Local = true
	case "production":
	default:
		return s, errors.New("APP_ENV must be local or production")
	}
	s.DatabaseURL = os.Getenv("DATABASE_URL")
	if strings.TrimSpace(s.DatabaseURL) == "" {
		return s, errors.New("DATABASE_URL is required")
	}
	n, err := strconv.ParseInt(cmp.Or(os.Getenv("DB_MAX_CONNS"), "10"), 10, 32)
	if err != nil || n < 1 || n > 1024 {
		return s, errors.New("DB_MAX_CONNS must be between 1 and 1024")
	}
	s.MaxConns = int32(n)
	switch strings.ToLower(os.Getenv("LOG_LEVEL")) {
	case "debug":
		s.Level = slog.LevelDebug
	case "", "info":
		s.Level = slog.LevelInfo
	case "warn":
		s.Level = slog.LevelWarn
	case "error":
		s.Level = slog.LevelError
	default:
		return s, errors.New("invalid LOG_LEVEL")
	}
	s.Collector = os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if !s.Local && s.Collector != "" && !strings.HasPrefix(s.Collector, "https://") {
		return s, errors.New("production OTLP requires HTTPS")
	}
	if s.AdminAddr, err = Address("ADMIN_ADDR", defaultAdmin); err != nil {
		return s, err
	}
	if s.StartupTimeout, err = Timeout("STARTUP_TIMEOUT", 5*time.Second); err != nil {
		return s, err
	}
	s.ShutdownTimeout, err = Timeout("SHUTDOWN_TIMEOUT", 10*time.Second)
	return s, err
}

// Timeout reads a positive duration up to five minutes.
func Timeout(name string, fallback time.Duration) (time.Duration, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 || d > 5*time.Minute {
		return 0, fmt.Errorf("%s must be positive and at most 5m", name)
	}
	return d, nil
}

// Address reads a TCP host and numeric port. An empty host is a wildcard bind.
func Address(name, fallback string) (string, error) {
	addr := cmp.Or(os.Getenv(name), fallback)
	host, port, err := net.SplitHostPort(addr)
	n, parseErr := strconv.ParseUint(port, 10, 16)
	if err != nil || parseErr != nil || n == 0 || strings.ContainsAny(host, " /?#@%\\\t\r\n") {
		return "", fmt.Errorf("invalid %s address", name)
	}
	return addr, nil
}

// TLS loads the process identity and dedicated trust roots. Only an explicit
// local profile may omit all three files. Callers must set the peer name
// (client) or require and verify a peer certificate (server).
func TLS(local bool) (*tls.Config, error) {
	ca, cert, key := os.Getenv("TLS_CA_FILE"), os.Getenv("TLS_CERT_FILE"), os.Getenv("TLS_KEY_FILE")
	if ca == "" && cert == "" && key == "" && local {
		return nil, nil
	}
	if ca == "" || cert == "" || key == "" {
		return nil, errors.New("mutual TLS requires TLS_CA_FILE, TLS_CERT_FILE and TLS_KEY_FILE")
	}
	roots := x509.NewCertPool()
	pem, err := os.ReadFile(ca)
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		return nil, errors.New("cannot load TLS_CA_FILE")
	}
	identity, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		return nil, errors.New("cannot load TLS certificate and key")
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{identity},
		RootCAs:      roots, ClientCAs: roots,
	}, nil
}
