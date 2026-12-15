//go:build integration

package app_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	catalogv1 "example.com/shop/internal/gen/go/shop/catalog/v1"
	"example.com/shop/internal/platform/pgtest"
	"example.com/shop/internal/platform/testkit"
	"example.com/shop/services/catalog/internal/app"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

func TestCatalogRun(t *testing.T) {
	service := testkit.LocalApp(t, "GRPC_ADDR")
	t.Setenv("DATABASE_URL", os.Getenv("CATALOG_DATABASE_URL"))
	creds := loopbackIdentity(t)
	t.Run("production rejects plaintext database", func(t *testing.T) {
		t.Setenv("APP_ENV", "production")
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		if err := app.Run(ctx); err == nil || err.Error() != "database startup failed" {
			t.Fatalf("expected database startup failure, got %v", err)
		}
	})
	service.Start(t, app.Run)
	conn, err := grpc.NewClient(service.API, grpc.WithTransportCredentials(creds))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	client := catalogv1.NewCatalogServiceClient(conn)
	got, err := client.GetProduct(pgtest.Context(t), &catalogv1.GetProductRequest{ProductId: "p1"})
	if err != nil || got.GetProductId() != "p1" || got.GetTitle() != "Tea" || got.GetDisplayTitle() != "Tea 100 g" {
		t.Fatalf("local mTLS lookup returned %v, %v", got, err)
	}
}

func loopbackIdentity(t *testing.T) credentials.TransportCredentials {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	leaf := &x509.Certificate{
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		KeyUsage:    x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, leaf, leaf, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	certPath, keyPath := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	cert := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(certPath, cert, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TLS_CA_FILE", certPath)
	t.Setenv("TLS_CERT_FILE", certPath)
	t.Setenv("TLS_KEY_FILE", keyPath)
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(cert)
	return credentials.NewTLS(&tls.Config{
		MinVersion: tls.VersionTLS13, RootCAs: roots,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
	})
}
