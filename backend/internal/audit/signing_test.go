package audit

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"testing"
)

func testSigner(t *testing.T) (FunctionSigner, ed25519.PublicKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("生成密钥: %v", err)
	}
	return FunctionSigner{
		SignFn:     func(data []byte) []byte { return ed25519.Sign(priv, data) },
		KeyIDValue: KeyIDForPublicKey(pub),
		Public:     pub,
	}, pub
}

func TestSignAndVerifyEntry(t *testing.T) {
	signer, pub := testSigner(t)
	entry := Entry{Seq: 4, Hash: "abc", ChainID: "default"}

	signature, keyID, err := SignEntryHex(signer, entry)
	if err != nil {
		t.Fatalf("SignEntryHex: %v", err)
	}
	if signature == "" || keyID != signer.KeyID() {
		t.Fatalf("签名 = %q keyID = %q", signature, keyID)
	}
	entry.Signature, entry.KeyID = signature, keyID
	if err := VerifyEntrySignature(pub, entry); err != nil {
		t.Fatalf("验签失败: %v", err)
	}

	tampered := entry
	tampered.Hash = "def"
	if err := VerifyEntrySignature(pub, tampered); err == nil {
		t.Fatal("篡改 hash 后必须验签失败")
	}

	otherChain := entry
	otherChain.ChainID = "other"
	if err := VerifyEntrySignature(pub, otherChain); err == nil {
		t.Fatal("换链后必须验签失败")
	}

	if _, _, err := SignEntryHex(nil, entry); err != nil {
		t.Fatalf("无签名器不应报错: %v", err)
	}
	unsigned := entry
	unsigned.Signature = ""
	if err := VerifyEntrySignature(pub, unsigned); err == nil {
		t.Fatal("未签名事件验签必须失败")
	}
}

func TestSignAndVerifyCheckpoint(t *testing.T) {
	signer, pub := testSigner(t)
	checkpoint := Checkpoint{OrgID: "org-1", Seq: 9, Hash: "hash-9"}

	signature, keyID, err := SignCheckpointHex(signer, checkpoint.OrgID, checkpoint.Seq, checkpoint.Hash)
	if err != nil {
		t.Fatalf("SignCheckpointHex: %v", err)
	}
	checkpoint.Signature, checkpoint.KeyID = signature, keyID
	if err := VerifyCheckpointSignature(pub, checkpoint); err != nil {
		t.Fatalf("checkpoint 验签失败: %v", err)
	}

	otherOrg := checkpoint
	otherOrg.OrgID = "org-2"
	if err := VerifyCheckpointSignature(pub, otherOrg); err == nil {
		t.Fatal("跨组织 replay 必须验签失败")
	}

	// An entry signature must not verify as a checkpoint signature.
	entry := Entry{Hash: "hash-9", ChainID: "default"}
	entrySig, _, err := SignEntryHex(signer, entry)
	if err != nil {
		t.Fatalf("SignEntryHex: %v", err)
	}
	replayed := checkpoint
	replayed.Signature = entrySig
	if err := VerifyCheckpointSignature(pub, replayed); err == nil {
		t.Fatal("事件签名不得当作 checkpoint 签名")
	}
}

func TestParsePublicKeyPEMAndKeyID(t *testing.T) {
	signer, pub := testSigner(t)
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatalf("序列化公钥: %v", err)
	}
	parsed, err := ParsePublicKeyPEM(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))
	if err != nil {
		t.Fatalf("ParsePublicKeyPEM: %v", err)
	}
	if KeyIDForPublicKey(parsed) != signer.KeyID() {
		t.Fatalf("公钥指纹不一致")
	}
	if _, err := ParsePublicKeyPEM([]byte("not pem")); err == nil {
		t.Fatal("非法 PEM 必须失败")
	}
}
