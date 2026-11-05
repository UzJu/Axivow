package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// PolicySigner signs platform policy snapshots so agents can verify them.
// The key is persisted beside the Agent CA and never leaves the deployment.
type PolicySigner struct {
	key    ed25519.PrivateKey
	pubPEM []byte
}

// LoadOrCreatePolicySigner loads the ed25519 private key from keyFile, creating
// and persisting one when absent (coordinated with the same lock-file scheme
// used for the CA).
func LoadOrCreatePolicySigner(keyFile string) (*PolicySigner, bool, error) {
	if data, err := os.ReadFile(keyFile); err == nil {
		signer, err := parsePolicySigner(data)
		return signer, false, err
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}

	lockPath := keyFile + ".lock"
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		// Another instance is generating; wait briefly for it.
		for i := 0; i < 100; i++ {
			if data, err := os.ReadFile(keyFile); err == nil {
				signer, err := parsePolicySigner(data)
				return signer, false, err
			}
			time.Sleep(100 * time.Millisecond)
		}
		return nil, false, errors.New("等待其他实例生成策略签名密钥超时")
	}
	if err != nil {
		return nil, false, fmt.Errorf("创建策略签名锁文件: %w", err)
	}
	_ = lock.Close()
	defer os.Remove(lockPath)

	if data, err := os.ReadFile(keyFile); err == nil {
		signer, err := parsePolicySigner(data)
		return signer, false, err
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, false, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return nil, false, err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, false, err
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})

	if err := os.MkdirAll(filepath.Dir(keyFile), 0o700); err != nil {
		return nil, false, err
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		return nil, false, err
	}
	return &PolicySigner{key: priv, pubPEM: pubPEM}, true, nil
}

func parsePolicySigner(data []byte) (*PolicySigner, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("策略签名私钥 PEM 无效")
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, errors.New("策略签名私钥必须是 ed25519")
	}
	pub := priv.Public().(ed25519.PublicKey)
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil, err
	}
	return &PolicySigner{
		key:    priv,
		pubPEM: pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}),
	}, nil
}

// Sign returns a detached signature over data.
func (s *PolicySigner) Sign(data []byte) []byte {
	return ed25519.Sign(s.key, data)
}

// PublicKeyPEM exposes the verification key for enrollment responses.
func (s *PolicySigner) PublicKeyPEM() []byte { return s.pubPEM }

// KeyID returns a stable fingerprint of the signing public key. It is the
// lowercase hex SHA-256 over the raw Ed25519 public key bytes, so the Agent can
// compute the same value from the pinned key and reject a command whose key_id
// does not match.
func (s *PolicySigner) KeyID() string {
	pub := s.key.Public().(ed25519.PublicKey)
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])
}
