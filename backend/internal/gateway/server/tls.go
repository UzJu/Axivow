package server

import (
	"crypto/tls"
	"fmt"
	"sync/atomic"
)

// TLSReloader holds the current certificate and can swap it without restart.
type TLSReloader struct {
	certFile string
	keyFile  string
	current  atomic.Pointer[tls.Certificate]
}

func NewTLSReloader(certFile, keyFile string) (*TLSReloader, error) {
	r := &TLSReloader{certFile: certFile, keyFile: keyFile}
	if err := r.Reload(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *TLSReloader) Reload() error {
	cert, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return fmt.Errorf("加载 TLS 证书: %w", err)
	}
	r.current.Store(&cert)
	return nil
}

func (r *TLSReloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	cert := r.current.Load()
	if cert == nil {
		return nil, fmt.Errorf("TLS 证书未加载")
	}
	return cert, nil
}
