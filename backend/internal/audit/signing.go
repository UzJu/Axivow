package audit

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"strconv"
)

// Signer signs audit hashes and checkpoints. Sign returns the detached
// signature bytes (normally Ed25519). KeyID identifies the verification key and
// is stored beside the signature so an offline verifier can select the key.
//
// A Store without a signer keeps Signature/KeyID empty and must be reported as
// unsigned; it must never fabricate a signature or key id.
type Signer interface {
	Sign([]byte) []byte
	KeyID() string
}

// PublicKeySigner is a Signer that can also expose its verification key. The
// PostgreSQL store uses it to verify checkpoints with the pinned deployment key
// instead of accepting a caller-supplied key.
type PublicKeySigner interface {
	Signer
	PublicKey() ed25519.PublicKey
}

// FunctionSigner adapts a function-based key holder (for example
// identity.PolicySigner) to the audit Signer interface.
type FunctionSigner struct {
	SignFn     func([]byte) []byte
	KeyIDValue string
	Public     ed25519.PublicKey
}

func (f FunctionSigner) Sign(data []byte) []byte { return f.SignFn(data) }
func (f FunctionSigner) KeyID() string           { return f.KeyIDValue }
func (f FunctionSigner) PublicKey() ed25519.PublicKey {
	return f.Public
}

// Domain-separated signing messages. The prefixes keep an entry signature from
// being replayed as a checkpoint signature (or vice versa). Both messages are
// newline-delimited ASCII so they can be rebuilt by an offline verifier from
// the exported JSONL row or the checkpoint record.
const (
	entrySignaturePrefix      = "axivow-audit-entry-v1"
	checkpointSignaturePrefix = "axivow-audit-checkpoint-v1"
)

// EntrySigningMessage is the exact byte string covered by an entry signature:
// the chain hash plus chain_id, so a signature cannot be replayed into another
// logical chain.
func EntrySigningMessage(e Entry) []byte {
	return []byte(entrySignaturePrefix + "\n" + e.ChainID + "\n" + e.Hash)
}

// CheckpointSigningMessage binds a checkpoint signature to the organization,
// seq and hash. Including the organization prevents cross-tenant replay.
func CheckpointSigningMessage(orgID string, seq int64, hash string) []byte {
	return []byte(checkpointSignaturePrefix + "\n" + orgID + "\n" +
		strconv.FormatInt(seq, 10) + "\n" + hash)
}

// SignEntryHex signs the entry's chain hash when a signer is configured. It
// returns ("", "") for a nil signer, which callers must surface as unsigned.
func SignEntryHex(s Signer, e Entry) (signature, keyID string, err error) {
	if s == nil {
		return "", "", nil
	}
	sig := s.Sign(EntrySigningMessage(e))
	if len(sig) == 0 {
		return "", "", errors.New("audit: 签名器返回空签名")
	}
	return hex.EncodeToString(sig), s.KeyID(), nil
}

// SignCheckpointHex signs a checkpoint hash when a signer is configured.
func SignCheckpointHex(s Signer, orgID string, seq int64, hash string) (signature, keyID string, err error) {
	if s == nil {
		return "", "", nil
	}
	sig := s.Sign(CheckpointSigningMessage(orgID, seq, hash))
	if len(sig) == 0 {
		return "", "", errors.New("audit: 签名器返回空签名")
	}
	return hex.EncodeToString(sig), s.KeyID(), nil
}

// VerifyHex checks a detached signature over message. An empty signature is a
// verification failure, not an unsigned success.
func VerifyHex(pub ed25519.PublicKey, message []byte, signatureHex string) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("audit: 验签公钥无效")
	}
	if signatureHex == "" {
		return errors.New("audit: 签名为空")
	}
	sig, err := hex.DecodeString(signatureHex)
	if err != nil {
		return fmt.Errorf("audit: 签名不是十六进制: %w", err)
	}
	if !ed25519.Verify(pub, message, sig) {
		return errors.New("audit: 签名校验失败")
	}
	return nil
}

// VerifyEntrySignature verifies an entry's signature with a pinned public key.
func VerifyEntrySignature(pub ed25519.PublicKey, e Entry) error {
	return VerifyHex(pub, EntrySigningMessage(e), e.Signature)
}

// VerifyCheckpointSignature verifies a checkpoint signature with a pinned key.
func VerifyCheckpointSignature(pub ed25519.PublicKey, cp Checkpoint) error {
	return VerifyHex(pub, CheckpointSigningMessage(cp.OrgID, cp.Seq, cp.Hash), cp.Signature)
}

// KeyIDForPublicKey returns the lowercase hex SHA-256 over the raw Ed25519
// public key. It matches identity.PolicySigner.KeyID so policy, command and
// audit signatures share one key identifier.
func KeyIDForPublicKey(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:])
}

// ParsePublicKeyPEM parses an Ed25519 public key from PKIX PEM ("PUBLIC KEY").
func ParsePublicKeyPEM(data []byte) (ed25519.PublicKey, error) {
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, errors.New("audit: 公钥 PEM 无效")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("audit: 解析公钥: %w", err)
	}
	pub, ok := parsed.(ed25519.PublicKey)
	if !ok {
		return nil, errors.New("audit: 验签公钥必须是 ed25519")
	}
	return pub, nil
}
