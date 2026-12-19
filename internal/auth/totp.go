package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/subtle"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/Hemmin-AI/AI-Routing-server/internal/crypto"
)

const (
	totpIssuer = "AI-Routing-server"
	totpPeriod = 30
	totpDigits = 6
)

// GenerateTOTPSecret generates a 20-byte random secret encoded as unpadded Base32.
func GenerateTOTPSecret() (string, error) {
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate totp secret: %w", err)
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf), nil
}

// BuildOTPAuthURL formats a standard otpauth://totp URI compatible with Google Authenticator, 1Password, and Authy.
func BuildOTPAuthURL(email, secret string) string {
	label := url.PathEscape(totpIssuer + ":" + email)
	q := url.Values{}
	q.Set("secret", secret)
	q.Set("issuer", totpIssuer)
	q.Set("algorithm", "SHA1")
	q.Set("digits", "6")
	q.Set("period", "30")
	return fmt.Sprintf("otpauth://totp/%s?%s", label, q.Encode())
}

// GenerateTOTPCode computes the RFC 6238 6-digit TOTP code for a given Base32 secret and instant.
func GenerateTOTPCode(secret string, at time.Time) (string, error) {
	norm := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(secret), " ", ""))
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(norm)
	if err != nil {
		// Retry with standard padding if caller supplied padded secret.
		key, err = base32.StdEncoding.DecodeString(norm)
		if err != nil {
			return "", fmt.Errorf("decode totp secret: %w", err)
		}
	}
	counter := uint64(at.UTC().Unix() / totpPeriod)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)

	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(msg[:])
	sum := mac.Sum(nil)

	offset := sum[len(sum)-1] & 0x0f
	binCode := (uint32(sum[offset]&0x7f) << 24) |
		(uint32(sum[offset+1]&0xff) << 16) |
		(uint32(sum[offset+2]&0xff) << 8) |
		uint32(sum[offset+3]&0xff)
	otp := binCode % 1_000_000
	return fmt.Sprintf("%06d", otp), nil
}

// VerifyTOTPCode verifies a 6-digit TOTP code allowing ±1 time step (±30s) clock skew.
func VerifyTOTPCode(secret, code string, now time.Time) bool {
	code = strings.TrimSpace(strings.ReplaceAll(code, " ", ""))
	if len(code) != totpDigits {
		return false
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	for _, delta := range []time.Duration{-totpPeriod * time.Second, 0, totpPeriod * time.Second} {
		expected, err := GenerateTOTPCode(secret, now.Add(delta))
		if err == nil && subtle.ConstantTimeCompare([]byte(expected), []byte(code)) == 1 {
			return true
		}
	}
	return false
}

// GenerateRecoveryCodes generates n one-time recovery codes (XXXX-XXXX) and their SHA-256 hex hashes.
func GenerateRecoveryCodes(n int) (plain []string, hashes []string, err error) {
	if n <= 0 {
		n = 8
	}
	plain = make([]string, 0, n)
	hashes = make([]string, 0, n)
	for i := 0; i < n; i++ {
		buf := make([]byte, 4)
		if _, err := rand.Read(buf); err != nil {
			return nil, nil, err
		}
		hx := strings.ToUpper(hex.EncodeToString(buf))
		code := hx[:4] + "-" + hx[4:]
		plain = append(plain, code)
		hashes = append(hashes, HashRecoveryCode(code))
	}
	return plain, hashes, nil
}

// HashRecoveryCode normalizes and hashes a recovery code for storage/lookup.
func HashRecoveryCode(code string) string {
	norm := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(code), "-", ""), " ", ""))
	return crypto.HashTokenHex("recovery:" + norm)
}
