package identity

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// InstallKeyPrefix marks a reusable install key. One-time enrollment codes are
// plain random tokens and never carry this prefix.
const installKeyPrefix = "axik"

// LoadOrCreateInstallKeySecret reads the 32-byte AES key used to encrypt the
// displayable install key, creating it with 0600 when missing. The path must
// be on a writable volume; the control plane never stores the plaintext key
// without this envelope.
func LoadOrCreateInstallKeySecret(path string) ([]byte, error) {
	if path == "" {
		return nil, errors.New("未配置 install_key_secret_file")
	}
	data, err := os.ReadFile(path)
	if err == nil {
		if len(data) != 32 {
			return nil, fmt.Errorf("安装密钥封装密钥长度必须为 32 字节（当前 %d）", len(data))
		}
		return data, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, secret, 0o600); err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, err
	}
	return secret, nil
}

// GenerateInstallKey returns a full reusable key, its display prefix and the
// SHA-256 hash stored for lookup. The full value is returned to the creator
// once and stored only encrypted.
func GenerateInstallKey() (key, prefix, hash string, err error) {
	random := make([]byte, 24)
	if _, err := rand.Read(random); err != nil {
		return "", "", "", err
	}
	prefixBytes := make([]byte, 4)
	if _, err := rand.Read(prefixBytes); err != nil {
		return "", "", "", err
	}
	prefix = hex.EncodeToString(prefixBytes)
	key = installKeyPrefix + "_" + prefix + "_" + base64.RawURLEncoding.EncodeToString(random)
	return key, prefix, HashToken(key), nil
}

// EncryptInstallKey seals the full key with AES-256-GCM. The returned string
// is nonce||ciphertext, base64 encoded.
func EncryptInstallKey(secret []byte, plaintext string) (string, error) {
	gcm, err := installKeyGCM(secret)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// ErrInstallKeyUndecryptable reports a ciphertext that cannot be opened with the
// current envelope secret, typically because the secret was replaced or the
// ciphertext was corrupted. Scope owners must re-issue the key; callers should
// not surface it as an internal error.
var ErrInstallKeyUndecryptable = errors.New("安装密钥解密失败")

// DecryptInstallKey opens a value produced by EncryptInstallKey.
func DecryptInstallKey(secret []byte, encoded string) (string, error) {
	data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return "", err
	}
	gcm, err := installKeyGCM(secret)
	if err != nil {
		return "", err
	}
	if len(data) < gcm.NonceSize() {
		return "", errors.New("安装密钥密文过短")
	}
	nonce, ciphertext := data[:gcm.NonceSize()], data[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", ErrInstallKeyUndecryptable
	}
	return string(plain), nil
}

func installKeyGCM(secret []byte) (cipher.AEAD, error) {
	if len(secret) != 32 {
		return nil, errors.New("安装密钥封装密钥长度必须为 32 字节")
	}
	block, err := aes.NewCipher(secret)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// HashInstallKey returns the SHA-256 lookup hash used by enrollment.
func HashInstallKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}
