package identity

import (
	"errors"

	"golang.org/x/crypto/bcrypt"
)

// bcryptCost is the minimum acceptable work factor for stored passwords.
// The phase-1 security baseline requires cost >= 12.
const bcryptCost = 12

// HashPassword returns a bcrypt hash of plain. It intentionally does not
// enforce a minimum length: the bootstrap seed (admin/123456) and one-time
// user initial passwords are short-lived and shorter than the 12-character
// rule that ValidateNewPassword enforces on user-chosen passwords.
func HashPassword(plain string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(plain), bcryptCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

// VerifyPassword reports whether plain matches a stored bcrypt hash. The
// comparison runs in constant time for any valid hash.
func VerifyPassword(hash, plain string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain)) == nil
}

// ValidateNewPassword enforces the password policy for user-chosen passwords.
func ValidateNewPassword(plain string) error {
	if len(plain) < 12 {
		return errors.New("新密码长度必须至少 12 个字符")
	}
	return nil
}
