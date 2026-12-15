//go:build integration

package contract_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

func TestCatalog(t *testing.T) {
	target := os.Getenv("CATALOG_TARGET")
	if target == "" {
		t.Fatal("set CATALOG_TARGET to the test Catalog host:port")
	}
	ca, cert, key := os.Getenv("TLS_CA_FILE"), os.Getenv("TLS_CERT_FILE"), os.Getenv("TLS_KEY_FILE")
	creds := insecure.NewCredentials()
	var roots *x509.CertPool
	if ca != "" || cert != "" || key != "" {
		pair, err := tls.LoadX509KeyPair(cert, key)
		if err != nil {
			t.Fatal(err)
		}
		pem, err := os.ReadFile(ca)
		if err != nil {
			t.Fatal(err)
		}
		roots = x509.NewCertPool()
		if !roots.AppendCertsFromPEM(pem) {
			t.Fatal("invalid TLS_CA_FILE")
		}
		creds = credentials.NewTLS(&tls.Config{RootCAs: roots, Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS13})
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		dialer := tls.Dialer{Config: &tls.Config{
			RootCAs: roots, Certificates: []tls.Certificate{pair}, NextProtos: []string{"h2"},
			MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12,
		}}
		conn, err := dialer.DialContext(ctx, "tcp", target)
		cancel()
		if conn != nil {
			_ = conn.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "protocol version") {
			t.Fatalf("expected a TLS 1.2 version rejection, got %v", err)
		}
	}
	client := catalogClient(t, target, creds)
	for _, tc := range []struct {
		id, title string
		price     int64
	}{
		{"p1", "Tea", 1250},
		{"free", "Free", 0},
	} {
		t.Run(tc.id, func(t *testing.T) {
			got, err := lookup(t, client, tc.id)
			if err != nil {
				t.Fatal(err)
			}
			if got.GetProductId() != tc.id || got.GetTitle() != tc.title || got.GetCurrency() != "RUB" ||
				got.UnitPriceMinor == nil || got.GetUnitPriceMinor() != tc.price {
				t.Fatalf("unexpected product snapshot: %v", got)
			}
			if tc.id == "free" && got.DisplayTitle != nil {
				t.Fatal("expected an absent display title")
			}
			if tc.id == "p1" && os.Getenv("EXPECT_TITLE") == "Tea 100 g" && got.GetDisplayTitle() != "Tea 100 g" {
				t.Fatal("expected the published display title")
			}
		})
	}
	_, hidden := lookup(t, client, "hidden")
	_, missing := lookup(t, client, "missing")
	if status.Code(hidden) != codes.NotFound || status.Code(missing) != codes.NotFound ||
		status.Convert(hidden).Message() != status.Convert(missing).Message() {
		t.Errorf("want indistinguishable NotFound replies, got %v and %v", hidden, missing)
	}
	if _, err := lookup(t, client, ""); status.Code(err) != codes.InvalidArgument {
		t.Errorf("empty product ID: got %v, want InvalidArgument", err)
	}
	if roots == nil {
		return
	}
	for _, tc := range []struct {
		name string
		cert tls.Certificate
	}{
		{"missing_client_certificate", tls.Certificate{}},
		{"untrusted_client", selfSignedClient(t)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requested atomic.Bool
			bad := catalogClient(t, target, credentials.NewTLS(&tls.Config{
				RootCAs: roots,

				GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
					requested.Store(true)
					return &tc.cert, nil
				},
			}))
			if _, err := lookup(t, bad, "p1"); !requested.Load() || status.Code(err) != codes.Unavailable {
				t.Fatalf("want transport refusal, certificate requested=%t, RPC error=%v", requested.Load(), err)
			}

			if _, err := lookup(t, catalogClient(t, target, creds), "p1"); err != nil {
				t.Fatalf("trusted client failed after refusal: %v", err)
			}
		})
	}
}

func catalogClient(t *testing.T, target string, creds credentials.TransportCredentials) catalogv1.CatalogServiceClient {
	t.Helper()
	conn, err := grpc.NewClient(target, grpc.WithTransportCredentials(creds))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return catalogv1.NewCatalogServiceClient(conn)
}

func lookup(t *testing.T, client catalogv1.CatalogServiceClient, id string) (*catalogv1.GetProductResponse, error) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	return client.GetProduct(ctx, &catalogv1.GetProductRequest{ProductId: id})
}

func selfSignedClient(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	leaf := &x509.Certificate{
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}
