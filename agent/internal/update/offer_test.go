package update

import (
	"crypto/ed25519"
	"runtime"
	"strings"
	"testing"
	"time"
)

// testDigest 是固定的 64 位十六进制摘要，用于 offer 字段格式校验。
const testDigest = "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08"

func validOffer() Offer {
	return Offer{
		JobID:            "job-1",
		Version:          "0.2.0",
		OS:               runtime.GOOS,
		Arch:             runtime.GOARCH,
		ArtifactSHA256:   testDigest,
		DeadlineUnixNano: time.Now().Add(time.Hour).UnixNano(),
	}
}

func signOffer(t *testing.T, priv ed25519.PrivateKey, o *Offer) {
	t.Helper()
	o.Signature = ed25519.Sign(priv, offerPayload(*o))
}

// TestOfferPayloadCanonical 锁定与 Backend 约定的行格式载荷，防止字段顺序或分隔符漂移。
func TestOfferPayloadCanonical(t *testing.T) {
	o := Offer{
		JobID:            "job-42",
		Version:          "1.2.3",
		OS:               "linux",
		Arch:             "amd64",
		ArtifactSHA256:   testDigest,
		DeadlineUnixNano: 1700000000000000000,
	}
	want := "axivow-upgrade\n1.2.3\nlinux\namd64\n" + testDigest + "\n1700000000000000000\njob-42"
	if got := string(offerPayload(o)); got != want {
		t.Fatalf("offer 载荷与约定不一致:\ngot  %q\nwant %q", got, want)
	}
}

func TestVerifyOfferValid(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	signOffer(t, priv, &o)
	if err := VerifyOffer(pub, o); err != nil {
		t.Fatalf("合法 offer 应通过校验: %v", err)
	}
}

func TestVerifyOfferRejectsTamperedPayload(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	signOffer(t, priv, &o)
	o.Version = "9.9.9"
	if err := VerifyOffer(pub, o); err == nil {
		t.Fatal("签名后篡改版本应被拒绝")
	}
}

func TestVerifyOfferRejectsWrongKey(t *testing.T) {
	_, priv := newKeyPair(t)
	otherPub, _ := newKeyPair(t)
	o := validOffer()
	signOffer(t, priv, &o)
	if err := VerifyOffer(otherPub, o); err == nil {
		t.Fatal("错误公钥应拒绝 offer 签名")
	}
}

func TestVerifyOfferRejectsExpired(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	o.DeadlineUnixNano = time.Now().Add(-time.Minute).UnixNano()
	signOffer(t, priv, &o)
	if err := VerifyOffer(pub, o); err == nil || !strings.Contains(err.Error(), "过期") {
		t.Fatalf("过期 offer 应被拒绝，得到 %v", err)
	}
}

func TestVerifyOfferRejectsOSMismatch(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	o.OS = "plan9"
	signOffer(t, priv, &o)
	if err := VerifyOffer(pub, o); err == nil || !strings.Contains(err.Error(), "OS") {
		t.Fatalf("OS 不匹配应被拒绝，得到 %v", err)
	}
}

func TestVerifyOfferRejectsArchMismatch(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	o.Arch = "mips64"
	signOffer(t, priv, &o)
	if err := VerifyOffer(pub, o); err == nil || !strings.Contains(err.Error(), "arch") {
		t.Fatalf("arch 不匹配应被拒绝，得到 %v", err)
	}
}

func TestVerifyOfferRejectsBadPubKeySize(t *testing.T) {
	o := validOffer()
	if err := VerifyOffer(ed25519.PublicKey("short"), o); err == nil {
		t.Fatal("非法公钥长度应被拒绝")
	}
}

// TestVerifyOfferRejectsNewlineInjection 防止行格式载荷被换行符注入歧义。
func TestVerifyOfferRejectsNewlineInjection(t *testing.T) {
	pub, priv := newKeyPair(t)
	o := validOffer()
	o.Version = "0.2.0\nevil"
	signOffer(t, priv, &o)
	if err := VerifyOffer(pub, o); err == nil || !strings.Contains(err.Error(), "换行符") {
		t.Fatalf("含换行符的字段应被拒绝，得到 %v", err)
	}
}

func TestCompareVersion(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"0.1.0", "0.2.0", -1},
		{"0.2.0", "0.10.0", -1},
		{"1.0", "1.0.1", -1},
		{"v1.2.3", "1.2.3", 0},
		{"2.0", "1.9.9", 1},
		{"1.2", "1.2.0", 0},
	}
	for _, c := range cases {
		if got := CompareVersion(c.a, c.b); got != c.want {
			t.Errorf("CompareVersion(%q, %q)=%d，期望 %d", c.a, c.b, got, c.want)
		}
		if got := compareVersion(c.a, c.b); got != c.want {
			t.Errorf("compareVersion(%q, %q)=%d，期望 %d", c.a, c.b, got, c.want)
		}
	}
	if !VersionGreater("0.2.0", "0.1.9") {
		t.Fatal("VersionGreater 判断错误")
	}
	if VersionGreater("0.2.0", "0.2.0") {
		t.Fatal("相同版本不应视为更高")
	}
}

func TestParseVersionOutput(t *testing.T) {
	if got := parseVersionOutput("Axivow Agent 1.2.3\n"); got != "1.2.3" {
		t.Fatalf("解析版本输出得到 %q", got)
	}
	if got := parseVersionOutput("v2.0.1"); got != "2.0.1" {
		t.Fatalf("解析带 v 前缀版本得到 %q", got)
	}
	if got := parseVersionOutput("   "); got != "" {
		t.Fatalf("空输出应返回空版本，得到 %q", got)
	}
}
