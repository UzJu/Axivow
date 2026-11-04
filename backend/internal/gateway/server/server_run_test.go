package server

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
)

// freeAddr reserves an ephemeral port and releases it so Run can bind it.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve address: %v", err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatalf("release address: %v", err)
	}
	return addr
}

// waitStatus polls url until it answers with want, which absorbs the race
// between starting Run and the listener becoming reachable.
func waitStatus(t *testing.T, client *http.Client, url string, want int) *http.Response {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		resp, err := client.Get(url)
		if err == nil {
			if resp.StatusCode == want {
				return resp
			}
			resp.Body.Close()
			last = fmt.Errorf("status %d, want %d", resp.StatusCode, want)
		} else {
			last = err
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("GET %s: %v", url, last)
	return nil
}

func TestRunServesAndShutsDown(t *testing.T) {
	addr := freeAddr(t)
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("echo"))
	})
	s := New(config.Config{Listen: config.Listen{Address: addr}}, inner, slog.Default())
	s.SetReady(true)

	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- s.Run(ctx) }()

	client := &http.Client{Timeout: 2 * time.Second}
	resp := waitStatus(t, client, "http://"+addr+"/livez", http.StatusOK)
	resp.Body.Close()
	resp = waitStatus(t, client, "http://"+addr+"/readyz", http.StatusOK)
	resp.Body.Close()
	resp = waitStatus(t, client, "http://"+addr+"/echo", http.StatusCreated)
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(body) != "echo" {
		t.Fatalf("body = %q, err = %v", body, err)
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned %v after graceful shutdown", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after context cancel")
	}
}

func TestRunFailsWhenAddressInUse(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	s := New(config.Config{Listen: config.Listen{Address: ln.Addr().String()}}, http.NotFoundHandler(), nil)
	if err := s.Run(context.Background()); err == nil {
		t.Fatal("want listen error for an occupied address")
	}
}

func TestRunTLSServesHTTPS(t *testing.T) {
	dir := t.TempDir()
	certFile, keyFile, pool := writeTLSCert(t, dir)
	addr := freeAddr(t)
	cfg := config.Config{Listen: config.Listen{
		Address: addr,
		TLS:     config.TLS{CertFile: certFile, KeyFile: keyFile},
	}}
	s := New(cfg, http.NotFoundHandler(), slog.Default())
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- s.Run(ctx) }()

	client := &http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}},
	}
	resp := waitStatus(t, client, "https://"+addr+"/livez", http.StatusOK)
	if resp.TLS == nil || resp.TLS.Version < tls.VersionTLS12 {
		t.Fatalf("negotiated TLS = %+v", resp.TLS)
	}
	resp.Body.Close()

	// The listener is TLS-only: Go's http server answers a plaintext request
	// with a 400 and never routes it to the handler.
	if plain, err := (&http.Client{Timeout: 2 * time.Second}).Get("http://" + addr + "/livez"); err == nil {
		plain.Body.Close()
		if plain.StatusCode != http.StatusBadRequest {
			t.Fatalf("plaintext status = %d, want 400", plain.StatusCode)
		}
	}

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after context cancel")
	}
}

func TestRunFailsOnUnreadableCertificate(t *testing.T) {
	dir := t.TempDir()
	addr := freeAddr(t)
	cfg := config.Config{Listen: config.Listen{
		Address: addr,
		TLS: config.TLS{
			CertFile: filepath.Join(dir, "missing.crt"),
			KeyFile:  filepath.Join(dir, "missing.key"),
		},
	}}
	s := New(cfg, http.NotFoundHandler(), slog.Default())
	err := s.Run(context.Background())
	if err == nil {
		t.Fatal("want error for unreadable TLS certificate")
	}
	if !strings.Contains(err.Error(), "TLS") {
		t.Fatalf("error = %v", err)
	}
	// Run must close the listener it opened before failing.
	ln, lerr := net.Listen("tcp", addr)
	if lerr != nil {
		t.Fatalf("listener was not released after TLS setup failure: %v", lerr)
	}
	ln.Close()
}

func TestTLSReloaderWithoutCertificate(t *testing.T) {
	var r TLSReloader
	if _, err := r.GetCertificate(nil); err == nil {
		t.Fatal("want error when no certificate was loaded")
	}
}

func TestNewTLSReloaderMissingFiles(t *testing.T) {
	dir := t.TempDir()
	if _, err := NewTLSReloader(filepath.Join(dir, "none.crt"), filepath.Join(dir, "none.key")); err == nil {
		t.Fatal("want error for missing certificate files")
	}
}

func TestTLSReloaderKeepsCertificateOnFailedReload(t *testing.T) {
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")
	keyFile := filepath.Join(dir, "key.pem")
	if err := writeCert(certFile, keyFile, 9); err != nil {
		t.Fatal(err)
	}
	r, err := NewTLSReloader(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(certFile); err != nil {
		t.Fatal(err)
	}
	if err := r.Reload(); err == nil {
		t.Fatal("want reload error for a removed certificate")
	}
	cert, err := r.GetCertificate(nil)
	if err != nil {
		t.Fatalf("GetCertificate after failed reload: %v", err)
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if leaf.SerialNumber.Cmp(big.NewInt(9)) != 0 {
		t.Fatalf("serial = %s, want 9", leaf.SerialNumber)
	}
}

func writeTLSCert(t *testing.T, dir string) (certFile, keyFile string, pool *x509.CertPool) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "gateway.test"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certFile = filepath.Join(dir, "server.crt")
	keyFile = filepath.Join(dir, "server.key")
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	pool = x509.NewCertPool()
	if !pool.AppendCertsFromPEM(certPEM) {
		t.Fatal("failed to build root pool")
	}
	return certFile, keyFile, pool
}
