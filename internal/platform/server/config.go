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

type Settings struct {
	Local                           bool
	Version                         string
	Level                           slog.Level
	AdminAddr                       string
	StartupTimeout, ShutdownTimeout time.Duration
	ReadinessDrainDelay             time.Duration
	MaxInFlight                     int
}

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
	var err error
	if s.AdminAddr, err = Address("ADMIN_ADDR", defaultAdmin); err != nil {
		return s, err
	}
	if s.StartupTimeout, err = Timeout("STARTUP_TIMEOUT", 5*time.Second); err != nil {
		return s, err
	}
	if s.ShutdownTimeout, err = Timeout("SHUTDOWN_TIMEOUT", 10*time.Second); err != nil {
		return s, err
	}
	if raw := os.Getenv("READINESS_DRAIN_DELAY"); raw != "" {
		s.ReadinessDrainDelay, err = time.ParseDuration(raw)
		if err != nil || s.ReadinessDrainDelay < 0 || s.ReadinessDrainDelay >= s.ShutdownTimeout {
			return s, errors.New("READINESS_DRAIN_DELAY must be nonnegative and shorter than SHUTDOWN_TIMEOUT")
		}
	}
	if raw := os.Getenv("MAX_IN_FLIGHT"); raw != "" {
		n, err := strconv.ParseUint(raw, 10, 32)
		if err != nil || n == 0 || n > 1_000_000 {
			return s, errors.New("MAX_IN_FLIGHT must be between 1 and 1000000")
		}
		s.MaxInFlight = int(n)
	}
	return s, nil
}

func CollectorEndpoint(local bool) (string, error) {
	endpoint := os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if !local && endpoint != "" && !strings.HasPrefix(endpoint, "https://") {
		return "", errors.New("production OTLP requires HTTPS")
	}
	return endpoint, nil
}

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

func Address(name, fallback string) (string, error) {
	addr := cmp.Or(os.Getenv(name), fallback)
	host, port, err := net.SplitHostPort(addr)
	n, parseErr := strconv.ParseUint(port, 10, 16)
	if err != nil || parseErr != nil || n == 0 || strings.ContainsAny(host, " /?#@%\\\t\r\n") {
		return "", fmt.Errorf("invalid %s address", name)
	}
	return addr, nil
}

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
