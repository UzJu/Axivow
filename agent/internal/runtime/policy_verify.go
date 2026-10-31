package runtime

import (
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"time"
)

// PolicySignPayload is the canonical byte sequence a policy signature covers.
// It binds version, expiry and YAML so none can be swapped independently.
func PolicySignPayload(version string, expiresAtUnixNano int64, policyYAML []byte) []byte {
	return []byte(fmt.Sprintf("axivow-policy\n%s\n%d\n", version, expiresAtUnixNano) + string(policyYAML))
}

// VerifyPolicy checks the platform signature and expiry before a snapshot is
// parsed or cached. A policy that fails verification must never drive Block.
func VerifyPolicy(pubPEM []byte, version string, expiresAtUnixNano int64, policyYAML, signature []byte) error {
	if len(pubPEM) == 0 {
		return errors.New("缺少平台策略公钥，拒绝应用策略")
	}
	block, _ := pem.Decode(pubPEM)
	if block == nil {
		return errors.New("平台策略公钥 PEM 无效")
	}
	pubAny, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return err
	}
	pub, ok := pubAny.(ed25519.PublicKey)
	if !ok {
		return errors.New("平台策略公钥必须是 ed25519")
	}
	if len(signature) == 0 {
		return errors.New("策略快照缺少签名")
	}
	if expiresAtUnixNano > 0 && time.Now().After(time.Unix(0, expiresAtUnixNano)) {
		return errors.New("策略快照签名已过期")
	}
	if !ed25519.Verify(pub, PolicySignPayload(version, expiresAtUnixNano, policyYAML), signature) {
		return errors.New("策略快照签名校验失败")
	}
	return nil
}
