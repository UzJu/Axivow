package identity

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"
)

// CA signs device client certificates for enrolled agents and issues the TLS
// server certificate. Its private key is a deployment secret persisted to a
// permission-restricted file so enrolled agents keep working across restarts.
type CA struct {
	cert    *x509.Certificate
	key     *ecdsa.PrivateKey
	certPEM []byte
}

// LoadOrCreateCA loads the CA from certFile/keyFile, creating and persisting a
// new one when both are absent. A half-present pair is a hard error rather
// than silently generating a new CA (which would invalidate every agent).
// Concurrent first starts coordinate through a lock file so replicas sharing
// the same volume agree on one CA.
func LoadOrCreateCA(certFile, keyFile string) (*CA, bool, error) {
	certExists := fileExists(certFile)
	keyExists := fileExists(keyFile)
	switch {
	case certExists && keyExists:
		ca, err := loadCA(certFile, keyFile)
		return ca, false, err
	case certExists != keyExists:
		return nil, false, fmt.Errorf("Agent CA 证书与私钥必须同时存在（cert=%v key=%v）", certExists, keyExists)
	}

	lockPath := keyFile + ".lock"
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		// Another instance is generating the CA; wait for it to finish.
		for i := 0; i < 100; i++ {
			time.Sleep(100 * time.Millisecond)
			if fileExists(certFile) && fileExists(keyFile) {
				ca, err := loadCA(certFile, keyFile)
				return ca, false, err
			}
		}
		return nil, false, errors.New("等待其他实例生成 Agent CA 超时")
	}
	if err != nil {
		return nil, false, fmt.Errorf("创建 CA 锁文件: %w", err)
	}
	_ = lock.Close()
	defer os.Remove(lockPath)

	// Re-check under the lock: another process may have won the race.
	if fileExists(certFile) && fileExists(keyFile) {
		ca, err := loadCA(certFile, keyFile)
		return ca, false, err
	}

	ca, err := NewCA()
	if err != nil {
		return nil, false, err
	}
	if err := ca.WriteFiles(certFile, keyFile); err != nil {
		return nil, false, fmt.Errorf("持久化 Agent CA: %w", err)
	}
	return ca, true, nil
}

// GenerateCAFile writes a fresh CA to the given paths. It refuses to
// overwrite an existing CA so operators never silently rotate it.
func GenerateCAFile(certFile, keyFile string) error {
	if fileExists(certFile) || fileExists(keyFile) {
		return fmt.Errorf("Agent CA 已存在，拒绝覆盖（cert=%s key=%s）", certFile, keyFile)
	}
	ca, err := NewCA()
	if err != nil {
		return err
	}
	return ca.WriteFiles(certFile, keyFile)
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func loadCA(certFile, keyFile string) (*CA, error) {
	certPEM, err := os.ReadFile(certFile)
	if err != nil {
		return nil, err
	}
	keyPEM, err := os.ReadFile(keyFile)
	if err != nil {
		return nil, err
	}
	certBlock, _ := pem.Decode(certPEM)
	if certBlock == nil {
		return nil, errors.New("CA 证书 PEM 无效")
	}
	cert, err := x509.ParseCertificate(certBlock.Bytes)
	if err != nil {
		return nil, err
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, errors.New("CA 私钥 PEM 无效")
	}
	key, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, err
	}
	ecKey, ok := key.(*ecdsa.PrivateKey)
	if !ok {
		return nil, errors.New("CA 私钥不是 ECDSA")
	}
	return &CA{cert: cert, key: ecKey, certPEM: certPEM}, nil
}

// WriteFiles persists the CA certificate (0644) and private key (0600).
func (c *CA) WriteFiles(certFile, keyFile string) error {
	if err := os.MkdirAll(filepath.Dir(certFile), 0o700); err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(c.key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(certFile, c.certPEM, 0o644); err != nil {
		return err
	}
	return os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600)
}

// NewCA generates a self-signed ECDSA P-256 certificate authority.
func NewCA() (*CA, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "Axivow Agent CA"},
		NotBefore:             time.Now().Add(-time.Minute),
		NotAfter:              time.Now().Add(10 * 365 * 24 * time.Hour),
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	return &CA{cert: cert, key: key, certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}, nil
}

// CertificatePEM returns the CA certificate in PEM form for the server_ca
// field of the enrollment response.
func (c *CA) CertificatePEM() []byte {
	return c.certPEM
}

// Pool returns a cert pool containing only this CA, used to verify agent
// client certificates and the CA-issued server certificate.
func (c *CA) Pool() *x509.CertPool {
	pool := x509.NewCertPool()
	pool.AddCert(c.cert)
	return pool
}

// IssueServerCertificate returns a TLS certificate for the given hosts, valid
// for ttl, signed by this CA.
func (c *CA) IssueServerCertificate(hosts []string, ttl time.Duration) (tls.Certificate, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: firstHost(hosts)},
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(ttl),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	for _, h := range hosts {
		if ip := net.ParseIP(h); ip != nil {
			tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
		} else {
			tmpl.DNSNames = append(tmpl.DNSNames, h)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.cert, &key.PublicKey, c.key)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, nil
}

func firstHost(hosts []string) string {
	if len(hosts) > 0 {
		return hosts[0]
	}
	return "axivow"
}

// ServerTLSConfig builds a TLS config that presents a CA-issued server
// certificate. When requireClientCert is true, peers must present a client
// certificate signed by this CA (agent-facing endpoints); otherwise client
// certs are requested but optional (browser-facing endpoints, where the
// agent upload path checks the verified chain itself).
func (c *CA) ServerTLSConfig(hosts []string, requireClientCert bool) (*tls.Config, error) {
	cert, err := c.IssueServerCertificate(hosts, 365*24*time.Hour)
	if err != nil {
		return nil, err
	}
	clientAuth := tls.VerifyClientCertIfGiven
	if requireClientCert {
		clientAuth = tls.RequireAndVerifyClientCert
	}
	return &tls.Config{
		Certificates: []tls.Certificate{cert},
		ClientCAs:    c.Pool(),
		ClientAuth:   clientAuth,
		MinVersion:   tls.VersionTLS12,
	}, nil
}

// SignCSR signs a PEM-encoded CSR and returns the PEM client certificate and
// its serial number (hex). The certificate is valid for ttl.
func (c *CA) SignCSR(csrPEM []byte, ttl time.Duration) (certPEM []byte, serial string, err error) {
	block, _ := pem.Decode(csrPEM)
	if block == nil {
		return nil, "", errors.New("无效的 CSR PEM")
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil {
		return nil, "", err
	}
	if err := csr.CheckSignature(); err != nil {
		return nil, "", err
	}
	serialBig, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, "", err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serialBig,
		Subject:      csr.Subject,
		NotBefore:    time.Now().Add(-time.Minute),
		NotAfter:     time.Now().Add(ttl),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.cert, csr.PublicKey, c.key)
	if err != nil {
		return nil, "", err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), serialBig.Text(16), nil
}
