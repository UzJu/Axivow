// Package upstream resolves provider credentials for the gateway data plane.
// Plaintext credentials are fetched from the Backend over the control-plane
// channel and cached briefly; they are never written to disk or logs.
package upstream

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	kekSize      = 32
	gcmNonceSize = 12
	gcmTagSize   = 16
)

// v2 sealed format (binary, versioned):
//
//	offset 0   4 bytes  magic "AXVW" (never valid JSON, so legacy blobs are
//	                    never mistaken for v2)
//	offset 4   1 byte   version 0x02
//	offset 5   12 bytes data-encryption-key (DEK) GCM nonce
//	offset 17  48 bytes DEK wrapped by the KEK (32-byte DEK + 16-byte tag)
//	offset 65  12 bytes payload GCM nonce
//	offset 77  ...      payload ciphertext (plaintext + 16-byte tag)
//
// Both GCM layers bind additional authenticated data: a fixed domain label for
// the layer plus the caller-supplied AAD. The DEK wrap and the payload are
// therefore both invalidated when the AAD (for example provider ID, trace ID
// or request ID) changes, so a party with database write access cannot move a
// ciphertext row to another provider/trace and still decrypt it. The caller
// chooses the AAD; callers must reject an empty AAD when binding is required.
//
// Legacy blobs are the older JSON envelope produced by Seal; they carry no
// version marker and no AAD binding. OpenWithAAD still decrypts them for
// historical rows, but they only gain AAD binding after being re-sealed with
// SealWithAAD.
const (
	v2Magic      = "AXVW"
	v2Version    = byte(0x02)
	v2HeaderSize = len(v2Magic) + 1

	// v2DEKCiphertextSize is fixed because DEK length equals kekSize.
	v2DEKCiphertextSize = kekSize + gcmTagSize
	// v2MinSize is the smallest valid v2 blob: header, both nonces, the
	// wrapped DEK and an empty payload with its GCM tag.
	v2MinSize = v2HeaderSize + gcmNonceSize + v2DEKCiphertextSize + gcmNonceSize + gcmTagSize

	v2DEKLabel  = "axivow/gateway/upstream/credential/v2/dek"
	v2DataLabel = "axivow/gateway/upstream/credential/v2/data"
)

// LoadKEK reads a 32-byte key from a Secret file. The file may hold raw bytes,
// hex (64 chars) or base64 (44 chars).
func LoadKEK(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseKEK(raw)
}

// ParseKEK accepts the three encodings LoadKEK supports.
func ParseKEK(raw []byte) ([]byte, error) {
	trimmed := strings.TrimSpace(string(raw))
	if len(trimmed) == kekSize*2 {
		if key, err := hex.DecodeString(trimmed); err == nil {
			return key, nil
		}
	}
	if len(trimmed) == base64.StdEncoding.EncodedLen(kekSize) {
		if key, err := base64.StdEncoding.DecodeString(trimmed); err == nil && len(key) == kekSize {
			return key, nil
		}
	}
	if len(raw) == kekSize {
		return append([]byte(nil), raw...), nil
	}
	return nil, fmt.Errorf("KEK 必须是 32 字节（原始、hex 或 base64）")
}

// Fixed AAD domains. Each sealed record type gets its own domain so the same
// identifier string in two tables (for example a provider ID that equals a
// trace ID) never yields the same AAD. The version suffix lets a future format
// change invalidate old bindings explicitly instead of silently.
const (
	credentialAADDomain   = "axivow/gateway/credential/provider/v1"
	traceContentAADDomain = "axivow/gateway/credential/trace-content/v1"
	requestLogAADDomain   = "axivow/gateway/credential/request-log/v1"
)

// CredentialAAD returns the fixed additional authenticated data for a sealed
// provider credential. New writes must use it together with SealWithAAD, and
// reads must use the same provider ID, so a ciphertext row moved to another
// provider row no longer decrypts.
func CredentialAAD(providerID string) []byte {
	return recordAAD(credentialAADDomain, providerID)
}

// TraceContentAAD returns the fixed AAD for a sealed captured trace body.
func TraceContentAAD(traceID string) []byte {
	return recordAAD(traceContentAADDomain, traceID)
}

// RequestLogAAD returns the fixed AAD for a sealed raw request-log record.
func RequestLogAAD(requestID string) []byte {
	return recordAAD(requestLogAADDomain, requestID)
}

// recordAAD joins the domain label and record ID with a NUL separator. The
// separator keeps the encoding unambiguous: a domain or ID containing the
// bytes of another domain cannot collide with a different (domain, id) pair.
func recordAAD(domain, id string) []byte {
	out := make([]byte, 0, len(domain)+1+len(id))
	out = append(out, domain...)
	out = append(out, 0)
	return append(out, id...)
}

type sealedBox struct {
	DEKNonce []byte `json:"dek_nonce"`
	DEK      []byte `json:"dek"`
	Nonce    []byte `json:"nonce"`
	Data     []byte `json:"data"`
}

// Seal encrypts plaintext with a random DEK and wraps the DEK with the KEK
// (AES-256-GCM envelope encryption). It emits the legacy JSON envelope without
// a version marker or AAD binding; new call sites should use SealWithAAD.
func Seal(kek, plaintext []byte) ([]byte, error) {
	if len(kek) != kekSize {
		return nil, errors.New("KEK 长度无效")
	}
	dek := make([]byte, kekSize)
	if _, err := rand.Read(dek); err != nil {
		return nil, err
	}
	dataNonce := make([]byte, gcmNonceSize)
	if _, err := rand.Read(dataNonce); err != nil {
		return nil, err
	}
	dataCT, err := gcmSeal(dek, dataNonce, plaintext, nil)
	if err != nil {
		return nil, err
	}
	dekNonce := make([]byte, gcmNonceSize)
	if _, err := rand.Read(dekNonce); err != nil {
		return nil, err
	}
	dekCT, err := gcmSeal(kek, dekNonce, dek, nil)
	if err != nil {
		return nil, err
	}
	return json.Marshal(sealedBox{DEKNonce: dekNonce, DEK: dekCT, Nonce: dataNonce, Data: dataCT})
}

// Open decrypts a legacy JSON-envelope blob. v2 blobs must be opened with
// OpenWithAAD; passing one here fails with a format error.
func Open(kek, blob []byte) ([]byte, error) {
	if len(kek) != kekSize {
		return nil, errors.New("KEK 长度无效")
	}
	return openLegacy(kek, blob)
}

// SealWithAAD encrypts plaintext into the versioned v2 binary format and binds
// both GCM layers to aad (see the v2 format description above). aad may be
// empty, but callers that need record-level binding should pass a stable,
// canonical encoding of the record identity (for example provider ID, trace ID
// and request ID) and reject empty AAD before calling.
func SealWithAAD(kek, plaintext, aad []byte) ([]byte, error) {
	if len(kek) != kekSize {
		return nil, errors.New("KEK 长度无效")
	}
	dek := make([]byte, kekSize)
	if _, err := rand.Read(dek); err != nil {
		return nil, err
	}
	dekNonce := make([]byte, gcmNonceSize)
	if _, err := rand.Read(dekNonce); err != nil {
		return nil, err
	}
	dataNonce := make([]byte, gcmNonceSize)
	if _, err := rand.Read(dataNonce); err != nil {
		return nil, err
	}
	dekCT, err := gcmSeal(kek, dekNonce, dek, v2AAD(v2DEKLabel, aad))
	if err != nil {
		return nil, err
	}
	if len(dekCT) != v2DEKCiphertextSize {
		return nil, errors.New("凭证加密失败")
	}
	dataCT, err := gcmSeal(dek, dataNonce, plaintext, v2AAD(v2DataLabel, aad))
	if err != nil {
		return nil, err
	}
	out := make([]byte, 0, v2HeaderSize+gcmNonceSize+len(dekCT)+gcmNonceSize+len(dataCT))
	out = append(out, v2Magic...)
	out = append(out, v2Version)
	out = append(out, dekNonce...)
	out = append(out, dekCT...)
	out = append(out, dataNonce...)
	out = append(out, dataCT...)
	return out, nil
}

// OpenWithAAD decrypts either format: v2 blobs require the same aad used at
// seal time; legacy JSON-envelope blobs have no AAD binding and ignore aad.
// Call IsV2 first when the caller must insist on AAD-bound ciphertext.
func OpenWithAAD(kek, sealed, aad []byte) ([]byte, error) {
	if len(kek) != kekSize {
		return nil, errors.New("KEK 长度无效")
	}
	if !hasV2Magic(sealed) {
		return openLegacy(kek, sealed)
	}
	if len(sealed) < v2HeaderSize || sealed[len(v2Magic)] != v2Version {
		return nil, errors.New("不支持的凭证密文版本")
	}
	return openV2(kek, sealed, aad)
}

// IsV2 reports whether blob is a versioned v2 blob. Legacy JSON envelopes
// return false.
func IsV2(blob []byte) bool {
	return hasV2Magic(blob) && len(blob) >= v2HeaderSize && blob[len(v2Magic)] == v2Version
}

func hasV2Magic(blob []byte) bool {
	return len(blob) >= len(v2Magic) && string(blob[:len(v2Magic)]) == v2Magic
}

func openV2(kek, blob, aad []byte) ([]byte, error) {
	if len(blob) < v2MinSize {
		return nil, errors.New("凭证密文格式无效")
	}
	off := v2HeaderSize
	dekNonce := blob[off : off+gcmNonceSize]
	off += gcmNonceSize
	dekCT := blob[off : off+v2DEKCiphertextSize]
	off += v2DEKCiphertextSize
	dataNonce := blob[off : off+gcmNonceSize]
	off += gcmNonceSize
	dataCT := blob[off:]

	dek, err := gcmOpen(kek, dekNonce, dekCT, v2AAD(v2DEKLabel, aad))
	if err != nil {
		return nil, errors.New("凭证解密失败")
	}
	out, err := gcmOpen(dek, dataNonce, dataCT, v2AAD(v2DataLabel, aad))
	if err != nil {
		return nil, errors.New("凭证解密失败")
	}
	return out, nil
}

func openLegacy(kek, blob []byte) ([]byte, error) {
	var box sealedBox
	if err := json.Unmarshal(blob, &box); err != nil {
		return nil, errors.New("凭证密文格式无效")
	}
	dek, err := gcmOpen(kek, box.DEKNonce, box.DEK, nil)
	if err != nil {
		return nil, errors.New("凭证解密失败")
	}
	out, err := gcmOpen(dek, box.Nonce, box.Data, nil)
	if err != nil {
		return nil, errors.New("凭证解密失败")
	}
	return out, nil
}

// v2AAD derives the per-layer AAD. The NUL separator keeps the fixed label
// unambiguous against arbitrary caller AAD bytes.
func v2AAD(label string, aad []byte) []byte {
	out := make([]byte, 0, len(label)+1+len(aad))
	out = append(out, label...)
	out = append(out, 0)
	return append(out, aad...)
}

func gcmSeal(key, nonce, plaintext, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, aad), nil
}

func gcmOpen(key, nonce, ciphertext, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ciphertext, aad)
}
