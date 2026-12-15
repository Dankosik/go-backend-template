package observe_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"example.com/shop/internal/platform/observe"
)

const otlpPrefix = "OTEL_EXPORTER_OTLP_"
const collectorSecret = "synthetic-collector-path"

func clearCollectorSettings(t *testing.T) {
	t.Helper()
	t.Setenv("SERVICE_INSTANCE_ID", "")
	t.Setenv("OTEL_TRACES_SAMPLER", "always_on")
	for _, signal := range []string{"", "TRACES_", "METRICS_"} {
		for _, field := range []string{"CERTIFICATE", "CLIENT_CERTIFICATE", "CLIENT_KEY", "TIMEOUT", "COMPRESSION", "PROTOCOL"} {
			t.Setenv(otlpPrefix+signal+field, "")
		}
	}
}

func collectorPEM(t *testing.T, kind string, der []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), collectorSecret+".pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func collectorClient(t *testing.T, name string, clients *x509.CertPool) (string, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		Subject:     pkix.Name{CommonName: name},
		NotBefore:   time.Now().Add(-time.Hour),
		NotAfter:    time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, priv)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	clients.AddCert(cert)
	key, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return collectorPEM(t, "CERTIFICATE", der), collectorPEM(t, "PRIVATE KEY", key)
}

func TestInvalidCollectorSettings(t *testing.T) {
	clearCollectorSettings(t)
	clients := x509.NewCertPool()
	cert, key := collectorClient(t, "one", clients)
	_, otherKey := collectorClient(t, "two", clients)
	missing := filepath.Join(t.TempDir(), collectorSecret)
	for _, tc := range []struct {
		name     string
		settings map[string]string
	}{
		{"missing CA", map[string]string{"CERTIFICATE": missing}},
		{"malformed CA", map[string]string{"TRACES_CERTIFICATE": key}},
		{"missing client key", map[string]string{"CLIENT_CERTIFICATE": cert}},
		{"missing client certificate", map[string]string{"METRICS_CLIENT_KEY": key}},
		{"mismatched override", map[string]string{"CLIENT_CERTIFICATE": cert, "CLIENT_KEY": key, "METRICS_CLIENT_KEY": otherKey}},
		{"missing client file", map[string]string{"CLIENT_CERTIFICATE": cert, "CLIENT_KEY": key, "TRACES_CLIENT_KEY": missing}},
		{"zero", map[string]string{"TIMEOUT": "0"}},
		{"negative", map[string]string{"TRACES_TIMEOUT": "-1"}},
		{"over limit", map[string]string{"METRICS_TIMEOUT": "300001"}},
		{"not decimal", map[string]string{"TIMEOUT": "0x10"}},
		{"duration", map[string]string{"TIMEOUT": "1s"}},
		{"overflow", map[string]string{"TIMEOUT": "18446744073709551617"}},
		{"secret timeout", map[string]string{"TIMEOUT": "2000", "TRACES_TIMEOUT": collectorSecret}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for field, value := range tc.settings {
				t.Setenv(otlpPrefix+field, value)
			}
			requireRejectedCollector(t, "https://127.0.0.1:4318")
		})
	}
	t.Run("TLS over cleartext", func(t *testing.T) {
		t.Setenv(otlpPrefix+"CERTIFICATE", cert)
		requireRejectedCollector(t, "http://127.0.0.1:4318")
	})
	for name, id := range map[string]string{
		"overlong":   strings.Repeat("x", 129),
		"whitespace": collectorSecret + " ",
		"non-ASCII":  collectorSecret + "é",
		"slash":      collectorSecret + "/node",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("SERVICE_INSTANCE_ID", id)
			requireRejectedCollector(t, "https://127.0.0.1:4318")
		})
	}
}

func requireRejectedCollector(t *testing.T, endpoint string) {
	t.Helper()
	var out bytes.Buffer
	defer log.SetOutput(log.Writer())
	defer log.SetFlags(log.Flags())
	defer slog.SetDefault(slog.Default())
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, nil)))
	stop, err := observe.Start(t.Context(), "orders", "v1", endpoint)
	if stop != nil {
		_ = stop(t.Context())
		t.Fatal("invalid collector settings installed an exporter")
	}
	if err == nil || strings.Contains(err.Error(), collectorSecret) || strings.Contains(out.String(), collectorSecret) {
		t.Fatal("expected a safe configuration error")
	}
}

func TestCollectorEffectiveSettings(t *testing.T) {
	clearCollectorSettings(t)
	t.Setenv(otlpPrefix+"TIMEOUT", collectorSecret)
	t.Setenv(otlpPrefix+"TRACES_TIMEOUT", "1")
	t.Setenv(otlpPrefix+"METRICS_TIMEOUT", "300000")
	t.Setenv("SERVICE_INSTANCE_ID", "X")
	receiver := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer receiver.Close()
	stop, err := observe.Start(t.Context(), "orders", "v1", receiver.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Setenv(otlpPrefix+"TRACES_TIMEOUT", "invalid")
	t.Setenv(otlpPrefix+"CLIENT_KEY", collectorSecret)
	t.Setenv("SERVICE_INSTANCE_ID", "/")
	stop, err = observe.Start(t.Context(), "orders", "v1", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := stop(t.Context()); err != nil {
		t.Fatal(err)
	}
}
