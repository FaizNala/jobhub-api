package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"math"
	"math/big"
	"strings"
)

// PasswordHasher handles password hashing and verification
type PasswordHasher struct{}

// NewPasswordHasher creates a new password hasher
func NewPasswordHasher() *PasswordHasher {
	return &PasswordHasher{}
}

// Hash returns SHA-256 hash of password
// In production, use bcrypt instead
func (ph *PasswordHasher) Hash(password string) string {
	hash := sha256.Sum256([]byte(password))
	return hex.EncodeToString(hash[:])
}

// Verify checks if password matches hash
func (ph *PasswordHasher) Verify(password, hash string) bool {
	return ph.Hash(password) == hash
}

// OTPGenerator generates and hashes OTP codes
type OTPGenerator struct {
	length int
}

// NewOTPGenerator creates a new OTP generator with specified length
func NewOTPGenerator(length int) *OTPGenerator {
	return &OTPGenerator{length: length}
}

// Generate creates a random numeric OTP code
func (og *OTPGenerator) Generate() (string, error) {
	max := big.NewInt(int64(math.Pow10(og.length)))
	num, err := rand.Int(rand.Reader, max)
	if err != nil {
		return "", err
	}

	code := num.String()
	// Pad with zeros if needed
	if len(code) < og.length {
		code = strings.Repeat("0", og.length-len(code)) + code
	}
	return code, nil
}

// Hash returns SHA-256 hash of OTP code
func (og *OTPGenerator) Hash(code string) string {
	hash := sha256.Sum256([]byte(code))
	return hex.EncodeToString(hash[:])
}

// Verify checks if code matches hash
func (og *OTPGenerator) Verify(code, hash string) bool {
	return og.Hash(code) == hash
}

// RandomString generates a random string of specified length
func RandomString(length int) (string, error) {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, length)
	for i := range b {
		num, err := rand.Int(rand.Reader, big.NewInt(int64(len(charset))))
		if err != nil {
			return "", err
		}
		b[i] = charset[num.Int64()]
	}
	return string(b), nil
}

// RefreshTokenHash generates hash for refresh token
// Use in sessions to store only hash, not token itself
func RefreshTokenHash(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
