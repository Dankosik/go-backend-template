package observe

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var instanceIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,128}$`)

type collector struct {
	base       *url.URL
	instanceID string
	traces     *http.Client
	metrics    *http.Client
}

func loadCollector(endpoint string) (collector, error) {
	if endpoint == "" {
		return collector{}, nil
	}
	base, err := url.Parse(endpoint)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" || base.User != nil || strings.ContainsAny(endpoint, "?#") {
		return collector{}, errors.New("telemetry: expected an HTTP(S) collector base URL without credentials, query or fragment")
	}
	id := os.Getenv("SERVICE_INSTANCE_ID")
	if id != "" && !instanceIDPattern.MatchString(id) {
		return collector{}, errors.New("telemetry: SERVICE_INSTANCE_ID must be 1 to 128 ASCII letters, digits, dots, underscores or hyphens")
	}
	traces, err := signalClient("TRACES", base.Scheme)
	if err != nil {
		return collector{}, err
	}
	metrics, err := signalClient("METRICS", base.Scheme)
	if err != nil {
		return collector{}, err
	}
	return collector{base: base, instanceID: id, traces: traces, metrics: metrics}, nil
}

func signalSetting(signal, field string) (string, string) {
	const prefix = "OTEL_EXPORTER_OTLP_"
	override := prefix + signal + "_" + field
	if value := os.Getenv(override); value != "" {
		return override, value
	}
	common := prefix + field
	return common, os.Getenv(common)
}

func signalTimeout(signal string) (time.Duration, error) {
	name, raw := signalSetting(signal, "TIMEOUT")
	if raw == "" {
		return 2 * time.Second, nil
	}
	ms, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || ms < 1 || ms > 300000 {
		return 0, fmt.Errorf("telemetry: %s must be 1 to 300000 decimal milliseconds", name)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

func signalClient(signal, scheme string) (*http.Client, error) {
	timeout, err := signalTimeout(signal)
	if err != nil {
		return nil, err
	}
	cfg, err := signalTLS(signal, scheme)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{Proxy: http.ProxyFromEnvironment, ForceAttemptHTTP2: true}
	if standard, ok := http.DefaultTransport.(*http.Transport); ok && standard != nil {
		transport = standard.Clone()
	}
	transport.TLSClientConfig = cfg
	if proxy := transport.Proxy; proxy != nil && cfg != nil && len(cfg.Certificates) != 0 {
		transport.Proxy = func(r *http.Request) (*url.URL, error) {
			u, err := proxy(r)
			if u != nil && strings.EqualFold(u.Scheme, "https") {
				return nil, errors.New("telemetry: cannot use a collector client certificate with an HTTPS proxy")
			}
			return u, err
		}
	}
	return &http.Client{
		Transport:     transport,
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}, nil
}

func signalTLS(signal, scheme string) (*tls.Config, error) {
	caName, ca := signalSetting(signal, "CERTIFICATE")
	certName, cert := signalSetting(signal, "CLIENT_CERTIFICATE")
	keyName, key := signalSetting(signal, "CLIENT_KEY")
	if ca == "" && cert == "" && key == "" {
		return nil, nil
	}
	if scheme != "https" {
		return nil, fmt.Errorf("telemetry: %s, %s and %s require HTTPS", caName, certName, keyName)
	}
	if (cert == "") != (key == "") {
		return nil, fmt.Errorf("telemetry: %s and %s must be configured together", certName, keyName)
	}
	cfg := &tls.Config{}
	if ca != "" {
		pem, err := os.ReadFile(ca)
		cfg.RootCAs = x509.NewCertPool()
		if err != nil || !cfg.RootCAs.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("telemetry: cannot load %s", caName)
		}
	}
	if cert != "" {
		pair, err := tls.LoadX509KeyPair(cert, key)
		if err != nil {
			return nil, fmt.Errorf("telemetry: cannot load %s and %s", certName, keyName)
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	return cfg, nil
}
