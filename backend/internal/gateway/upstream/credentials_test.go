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

func TestSealWithAADRoundTrip(t *testing.T) {
	kek := bytes.Repeat([]byte{7}, 32)
	plaintext := []byte("sk-test-123")
	aad := []byte("provider=openai|trace=t-1|request=r-1")
	blob, err := SealWithAAD(kek, plaintext, aad)
	if err != nil {
		t.Fatal(err)
	}
	if !IsV2(blob) {
		t.Fatal("SealWithAAD 应输出 v2 格式")
	}
	if bytes.HasPrefix(blob, []byte("{")) {
		t.Fatal("v2 不应是 JSON 旧格式")
	}
	if bytes.Contains(blob, plaintext) || bytes.Contains(blob, aad) {
		t.Fatal("v2 密文包含明文或 AAD")
	}
	got, err := OpenWithAAD(kek, blob, aad)
	if err != nil || !bytes.Equal(got, plaintext) {
		t.Fatalf("got %q err %v", got, err)
	}
	// Empty AAD is allowed when the caller supplies it consistently.
	emptyBlob, err := SealWithAAD(kek, plaintext, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenWithAAD(kek, emptyBlob, nil); err != nil || !bytes.Equal(got, plaintext) {
		t.Fatalf("empty AAD round trip: got %q err %v", got, err)
	}
	// Empty plaintext is valid.
	emptyBlob, err = SealWithAAD(kek, nil, aad)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenWithAAD(kek, emptyBlob, aad); err != nil || len(got) != 0 {
		t.Fatalf("empty plaintext round trip: got %q err %v", got, err)
	}
}

func TestSealWithAADBindsAAD(t *testing.T) {
	kek := bytes.Repeat([]byte{7}, 32)
	blob, err := SealWithAAD(kek, []byte("secret"), []byte("provider=openai"))
	if err != nil {
		t.Fatal(err)
	}
	for _, aad := range [][]byte{
		[]byte("provider=anthropic"),
		[]byte("provider=openai|trace=t-1"),
		nil,
	} {
		if _, err := OpenWithAAD(kek, blob, aad); err == nil {
			t.Fatalf("AAD %q 不应解密成功", aad)
		}
	}
}

func TestSealWithAADDetectsTampering(t *testing.T) {
	kek := bytes.Repeat([]byte{1}, 32)
	aad := []byte("trace=t-1")
	seal := func() []byte {
		blob, err := SealWithAAD(kek, []byte("secret"), aad)
		if err != nil {
			t.Fatal(err)
		}
		return blob
	}

	dekNonce := seal()
	dekNonce[v2HeaderSize] ^= 0xff
	if _, err := OpenWithAAD(kek, dekNonce, aad); err == nil {
		t.Fatal("篡改 DEK nonce 不应解密成功")
	}

	dataNonceOff := v2HeaderSize + gcmNonceSize + v2DEKCiphertextSize
	dataNonce := seal()
	dataNonce[dataNonceOff] ^= 0xff
	if _, err := OpenWithAAD(kek, dataNonce, aad); err == nil {
		t.Fatal("篡改数据 nonce 不应解密成功")
	}

	dekCT := seal()
	dekCT[v2HeaderSize+gcmNonceSize] ^= 0xff
	if _, err := OpenWithAAD(kek, dekCT, aad); err == nil {
		t.Fatal("篡改 DEK 密文不应解密成功")
	}

	dataCT := seal()
	dataCT[len(dataCT)-1] ^= 0xff
	if _, err := OpenWithAAD(kek, dataCT, aad); err == nil {
		t.Fatal("篡改数据密文不应解密成功")
	}

	truncated := seal()
	if _, err := OpenWithAAD(kek, truncated[:v2MinSize-1], aad); err == nil {
		t.Fatal("截断密文不应解密成功")
	}
}

func TestRecordAADConstruction(t *testing.T) {
	cases := []struct {
		name string
		fn   func(string) []byte
	}{
		{"credential", CredentialAAD},
		{"trace-content", TraceContentAAD},
		{"request-log", RequestLogAAD},
	}
	for _, tc := range cases {
		a := tc.fn("id-1")
		b := tc.fn("id-1")
		if !bytes.Equal(a, b) {
			t.Fatalf("%s: 相同 ID 的 AAD 不一致", tc.name)
		}
		if bytes.Equal(a, tc.fn("id-2")) {
			t.Fatalf("%s: 不同 ID 的 AAD 不应相等", tc.name)
		}
		if !bytes.Contains(a, []byte{0}) {
			t.Fatalf("%s: AAD 必须包含 NUL 分隔符", tc.name)
		}
		if !bytes.HasSuffix(a, []byte("id-1")) {
			t.Fatalf("%s: AAD 必须以记录 ID 结尾", tc.name)
		}
	}
	// The same identifier in different record types must not share AAD.
	id := "same-id"
	aads := [][]byte{CredentialAAD(id), TraceContentAAD(id), RequestLogAAD(id)}
	for i := range aads {
		for j := i + 1; j < len(aads); j++ {
			if bytes.Equal(aads[i], aads[j]) {
				t.Fatalf("记录类型 %d 与 %d 的 AAD 不应相等", i, j)
			}
		}
	}
}

func TestAADConstructorsBindSealedRecords(t *testing.T) {
	kek := bytes.Repeat([]byte{6}, 32)
	blob, err := SealWithAAD(kek, []byte("sk-secret"), CredentialAAD("provider-a"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := OpenWithAAD(kek, blob, CredentialAAD("provider-a")); err != nil || string(got) != "sk-secret" {
		t.Fatalf("同 provider 解密失败: %q %v", got, err)
	}
	if _, err := OpenWithAAD(kek, blob, CredentialAAD("provider-b")); err == nil {
		t.Fatal("换 provider ID 后不应解密成功")
	}
	if _, err := OpenWithAAD(kek, blob, TraceContentAAD("provider-a")); err == nil {
		t.Fatal("换记录类型后不应解密成功")
	}
}

func TestOpenWithAADLegacyCompatibility(t *testing.T) {
	kek := bytes.Repeat([]byte{9}, 32)
	plaintext := []byte("legacy-secret")
	legacy, err := Seal(kek, plaintext)
	if err != nil {
		t.Fatal(err)
	}
	if IsV2(legacy) {
		t.Fatal("旧 JSON 信封不应被识别为 v2")
	}
	// Legacy blobs decrypt as before, and OpenWithAAD also accepts them
	// (ignoring AAD since they carry no binding).
	if got, err := Open(kek, legacy); err != nil || !bytes.Equal(got, plaintext) {
		t.Fatalf("Open legacy: got %q err %v", got, err)
	}
	if got, err := OpenWithAAD(kek, legacy, []byte("ignored")); err != nil || !bytes.Equal(got, plaintext) {
		t.Fatalf("OpenWithAAD legacy: got %q err %v", got, err)
	}
	// A v2 blob must not be opened through the legacy-only Open.
	v2, err := SealWithAAD(kek, plaintext, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open(kek, v2); err == nil {
		t.Fatal("Open 不应接受 v2 密文")
	}
}

func TestIsV2(t *testing.T) {
	if IsV2(nil) || IsV2([]byte("{}")) || IsV2([]byte(v2Magic)) {
		t.Fatal("非 v2 输入不应识别为 v2")
	}
	if IsV2([]byte(v2Magic + string([]byte{0x03}) + strings.Repeat("x", v2MinSize))) {
		t.Fatal("未知版本不应识别为 v2")
	}
	kek := bytes.Repeat([]byte{2}, 32)
	blob, err := SealWithAAD(kek, []byte("x"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !IsV2(blob) {
		t.Fatal("v2 密文应识别为 v2")
	}
	if _, err := OpenWithAAD(kek, []byte(v2Magic+string([]byte{0x03})), nil); err == nil {
		t.Fatal("未知版本应解密失败")
	}
}

func TestSealWithAADUniqueNonces(t *testing.T) {
	kek := bytes.Repeat([]byte{4}, 32)
	aad := []byte("trace=t-2")
	plaintext := []byte("same plaintext")
	seen := make(map[string]bool)
	for i := 0; i < 64; i++ {
		blob, err := SealWithAAD(kek, plaintext, aad)
		if err != nil {
			t.Fatal(err)
		}
		dekNonce := blob[v2HeaderSize : v2HeaderSize+gcmNonceSize]
		dataNonceOff := v2HeaderSize + gcmNonceSize + v2DEKCiphertextSize
		dataNonce := blob[dataNonceOff : dataNonceOff+gcmNonceSize]
		for _, nonce := range [][]byte{dekNonce, dataNonce} {
			if seen[string(nonce)] {
				t.Fatal("nonce 重复")
			}
			seen[string(nonce)] = true
		}
		if seen[string(blob)] {
			t.Fatal("密文重复")
		}
		seen[string(blob)] = true
	}
}

func TestSealWithAADRejectsBadKEK(t *testing.T) {
	for _, kek := range [][]byte{nil, bytes.Repeat([]byte{1}, 16), bytes.Repeat([]byte{1}, 33)} {
		if _, err := SealWithAAD(kek, []byte("x"), nil); err == nil {
			t.Fatalf("KEK 长度 %d 应被拒绝", len(kek))
		}
		if _, err := OpenWithAAD(kek, []byte("x"), nil); err == nil {
			t.Fatalf("OpenWithAAD KEK 长度 %d 应被拒绝", len(kek))
		}
	}
}
