package upstream

import (
	"bytes"
	"strings"
	"testing"
)

func TestSealOpenRoundTrip(t *testing.T) {
	kek := bytes.Repeat([]byte{7}, 32)
	blob, err := Seal(kek, []byte("sk-test-123"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(blob, []byte("sk-test-123")) {
		t.Fatal("密文包含明文")
	}
	got, err := Open(kek, blob)
	if err != nil || string(got) != "sk-test-123" {
		t.Fatalf("got %q err %v", got, err)
	}
	// A different KEK must not decrypt.
	if _, err := Open(bytes.Repeat([]byte{8}, 32), blob); err == nil {
		t.Fatal("错误 KEK 不应解密成功")
	}
}

func TestOpenDetectsTampering(t *testing.T) {
	kek := bytes.Repeat([]byte{1}, 32)
	blob, _ := Seal(kek, []byte("secret"))
	blob[len(blob)/2] ^= 0xff
	if _, err := Open(kek, blob); err == nil {
		t.Fatal("篡改密文不应解密成功")
	}
}

func TestParseKEKEncodings(t *testing.T) {
	raw := bytes.Repeat([]byte{3}, 32)
	if _, err := ParseKEK(raw); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseKEK([]byte("000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f")); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseKEK([]byte("short")); err == nil || strings.Contains(err.Error(), "short") {
		t.Fatalf("want length error without echoing input, got %v", err)
	}
}
