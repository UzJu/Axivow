package update

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
)

func newKeyPair(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestUpdateRejectsBadSignature(t *testing.T) {
	_, priv := newKeyPair(t)
	otherPub, _ := newKeyPair(t) // 不同公钥验证签名
	manifest := Manifest{Version: "0.2.0", OS: "darwin", Arch: "arm64", FileSHA256: "deadbeef"}
	sig, err := manifest.Sign(priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := manifest.Verify(otherPub, sig, "darwin", "arm64", nil); err == nil {
		t.Fatal("错误公钥应拒绝签名")
	}
}

func TestUpdateRejectsDigestMismatch(t *testing.T) {
	pub, priv := newKeyPair(t)
	manifest := Manifest{Version: "0.2.0", OS: "darwin", Arch: "arm64", FileSHA256: "0123456789abcdef"}
	sig, _ := manifest.Sign(priv)
	if err := manifest.Verify(pub, sig, "darwin", "arm64", []byte("actual-artifact")); err == nil {
		t.Fatal("摘要不匹配应拒绝")
	}
}

func TestUpdateRollbackRestoresPreviousVersion(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.Apply("0.1.0", "0.1.0", []byte("old-binary")); err != nil {
		t.Fatal(err)
	}
	if err := store.Apply("0.2.0", "0.2.0", []byte("new-binary")); err != nil {
		t.Fatal(err)
	}
	if v, _ := store.CurrentVersion(); v != "0.2.0" {
		t.Fatalf("Apply 后当前版本=%s，期望 0.2.0", v)
	}
	rolled, err := store.Rollback()
	if err != nil {
		t.Fatal(err)
	}
	if rolled != "0.1.0" {
		t.Fatalf("回滚版本=%s，期望 0.1.0", rolled)
	}
	if v, _ := store.CurrentVersion(); v != "0.1.0" {
		t.Fatalf("回滚后当前版本=%s，期望 0.1.0", v)
	}
}

func TestUpdateRejectsDowngrade(t *testing.T) {
	store := NewStore(t.TempDir())
	if err := store.Apply("0.2.0", "0.2.0", nil); err != nil {
		t.Fatal(err)
	}
	if err := store.Apply("0.1.0", "0.1.0", nil); err == nil {
		t.Fatal("降级应被拒绝（应走回滚）")
	}
}
