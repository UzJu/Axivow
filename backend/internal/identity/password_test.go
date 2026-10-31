package identity

import "testing"

func TestPasswordHashNeverEqualsPlaintext(t *testing.T) {
	const plain = "a-plain-password"
	hash, err := HashPassword(plain)
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if hash == plain {
		t.Fatal("存储的密码哈希与明文相同")
	}
	if !VerifyPassword(hash, plain) {
		t.Fatal("正确密码未通过校验")
	}
	if VerifyPassword(hash, "some-other-password") {
		t.Fatal("错误密码通过了校验")
	}
}

func TestValidateNewPasswordMinimumLength(t *testing.T) {
	if err := ValidateNewPassword("short"); err == nil {
		t.Fatal("短密码未按 12 字符下限拒绝")
	}
	if err := ValidateNewPassword("a-long-enough-password"); err != nil {
		t.Fatalf("合规密码被拒绝: %v", err)
	}
}
