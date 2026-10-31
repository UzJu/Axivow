package enrollment

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// BuildClient builds an HTTP client that trusts caPEM (when provided) and,
// when certPEM/keyPEM are provided, presents them as a client certificate.
func BuildClient(caPEM, certPEM, keyPEM []byte) (*http.Client, error) {
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if len(caPEM) > 0 {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(caPEM) {
			return nil, errors.New("CA 证书 PEM 无效")
		}
		tlsConfig.RootCAs = pool
	}
	if len(certPEM) > 0 && len(keyPEM) > 0 {
		cert, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			return nil, fmt.Errorf("加载设备证书/私钥: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: tlsConfig}, Timeout: 30 * time.Second}, nil
}

// Renew rotates the client certificate over mTLS using the existing identity.
// The private key is reused; only the certificate is replaced.
func Renew(ctx context.Context, agentEndpoint, identityDir, installationID string) error {
	certPEM, err := os.ReadFile(filepath.Join(identityDir, "client.pem"))
	if err != nil {
		return err
	}
	keyPEM, err := os.ReadFile(filepath.Join(identityDir, "private.pem"))
	if err != nil {
		return err
	}
	caPEM, err := os.ReadFile(filepath.Join(identityDir, "ca.pem"))
	if err != nil {
		return err
	}
	csrPEM, err := csrFromKeyPEM(keyPEM)
	if err != nil {
		return err
	}
	client, err := BuildClient(caPEM, certPEM, keyPEM)
	if err != nil {
		return err
	}
	body, _ := json.Marshal(map[string]string{"installation_id": installationID, "csr": string(csrPEM)})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(agentEndpoint, "/")+"/api/v1/agent/renew", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("续期失败（%d）：%s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	var out struct {
		ClientCert string `json:"client_certificate"`
		ServerCA   string `json:"server_ca"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return err
	}
	if err := writeFileAtomic(filepath.Join(identityDir, "client.pem"), []byte(out.ClientCert), 0o600); err != nil {
		return err
	}
	if out.ServerCA != "" {
		if err := writeFileAtomic(filepath.Join(identityDir, "ca.pem"), []byte(out.ServerCA), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// CertExpiry returns the NotAfter of the stored client certificate.
func CertExpiry(identityDir string) (time.Time, error) {
	data, err := os.ReadFile(filepath.Join(identityDir, "client.pem"))
	if err != nil {
		return time.Time{}, err
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return time.Time{}, errors.New("客户端证书 PEM 无效")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return time.Time{}, err
	}
	return cert.NotAfter, nil
}

func csrFromKeyPEM(keyPEM []byte) ([]byte, error) {
	block, _ := pem.Decode(keyPEM)
	if block == nil {
		return nil, errors.New("私钥 PEM 无效")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	csrDER, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{
		Subject: pkix.Name{CommonName: "axivow-agent"},
	}, key)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER}), nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".identity-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
