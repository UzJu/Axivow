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

const kekSize = 32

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

type sealedBox struct {
	DEKNonce []byte `json:"dek_nonce"`
	DEK      []byte `json:"dek"`
	Nonce    []byte `json:"nonce"`
	Data     []byte `json:"data"`
}

// Seal encrypts plaintext with a random DEK and wraps the DEK with the KEK
// (AES-256-GCM envelope encryption).
func Seal(kek, plaintext []byte) ([]byte, error) {
	if len(kek) != kekSize {
		return nil, errors.New("KEK 长度无效")
	}
	dek := make([]byte, kekSize)
	if _, err := rand.Read(dek); err != nil {
		return nil, err
	}
	dataNonce := make([]byte, 12)
	if _, err := rand.Read(dataNonce); err != nil {
		return nil, err
	}
	dataCT, err := gcmSeal(dek, dataNonce, plaintext)
	if err != nil {
		return nil, err
	}
	dekNonce := make([]byte, 12)
	if _, err := rand.Read(dekNonce); err != nil {
		return nil, err
	}
	dekCT, err := gcmSeal(kek, dekNonce, dek)
	if err != nil {
		return nil, err
	}
	return json.Marshal(sealedBox{DEKNonce: dekNonce, DEK: dekCT, Nonce: dataNonce, Data: dataCT})
}

func Open(kek, blob []byte) ([]byte, error) {
	if len(kek) != kekSize {
		return nil, errors.New("KEK 长度无效")
	}
	var box sealedBox
	if err := json.Unmarshal(blob, &box); err != nil {
		return nil, errors.New("凭证密文格式无效")
	}
	dek, err := gcmOpen(kek, box.DEKNonce, box.DEK)
	if err != nil {
		return nil, errors.New("凭证解密失败")
	}
	out, err := gcmOpen(dek, box.Nonce, box.Data)
	if err != nil {
		return nil, errors.New("凭证解密失败")
	}
	return out, nil
}

func gcmSeal(key, nonce, plaintext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(nil, nonce, plaintext, nil), nil
}

func gcmOpen(key, nonce, ciphertext []byte) ([]byte, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Open(nil, nonce, ciphertext, nil)
}
