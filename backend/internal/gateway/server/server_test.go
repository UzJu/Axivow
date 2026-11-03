package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/UzJu/Axivow/backend/internal/gateway/config"
)

func TestLivezAlwaysOK(t *testing.T) {
	s := New(config.Config{}, http.NotFoundHandler(), slog.Default())
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/livez", nil))
	if rec.Code != 200 {
		t.Fatalf("livez = %d", rec.Code)
	}
}

func TestReadyzReflectsState(t *testing.T) {
	s := New(config.Config{}, http.NotFoundHandler(), slog.Default())
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != 503 {
		t.Fatalf("want 503 before ready, got %d", rec.Code)
	}
	s.SetReady(true)
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))
	if rec.Code != 200 {
		t.Fatalf("want 200 after ready, got %d", rec.Code)
	}
}

func TestPanicRecovered(t *testing.T) {
	h := recoverMiddleware(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") }), slog.Default())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != 500 {
		t.Fatalf("want 500, got %d", rec.Code)
	}
}

func TestTLSReloaderPicksUpNewCert(t *testing.T) {
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")
	keyFile := filepath.Join(dir, "key.pem")
	if err := writeCert(certFile, keyFile, 1); err != nil {
		t.Fatal(err)
	}
	r, err := NewTLSReloader(certFile, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := r.GetCertificate(nil)
	if first.Leaf == nil {
		leaf, err := x509.ParseCertificate(first.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		first.Leaf = leaf
	}
	if err := writeCert(certFile, keyFile, 2); err != nil {
		t.Fatal(err)
	}
	if err := r.Reload(); err != nil {
		t.Fatal(err)
	}
	second, _ := r.GetCertificate(nil)
	if first.Leaf.SerialNumber.Cmp(big.NewInt(2)) == 0 {
		t.Fatal("first cert unexpectedly serial 2")
	}
	leaf, err := x509.ParseCertificate(second.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if leaf.SerialNumber.Cmp(big.NewInt(2)) != 0 {
		t.Fatalf("reloaded serial = %s", leaf.SerialNumber)
	}
}

func writeCert(certFile, keyFile string, serial int64) error {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: "gateway.test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(certFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	return os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600)
}
