package crypto

import (
	"bytes"
	"encoding/base64"
	"strings"
	"testing"
)

func testKey(seed byte) []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i) ^ seed
	}
	return k
}

func TestCipherRoundTripAndTamperRejection(t *testing.T) {
	c1, err := NewCipher(testKey(0xAA))
	if err != nil {
		t.Fatalf("NewCipher error: %v", err)
	}
	c2, err := NewCipher(testKey(0xBB))
	if err != nil {
		t.Fatalf("NewCipher error: %v", err)
	}

	secret := []byte(`{"api_key":"sk-secret-value-12345"}`)
	enc1, err := c1.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt error: %v", err)
	}
	enc2, err := c1.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt error: %v", err)
	}
	if enc1 == enc2 {
		t.Fatal("expected distinct nonces to yield distinct ciphertexts")
	}

	dec, err := c1.Decrypt(enc1)
	if err != nil {
		t.Fatalf("Decrypt error: %v", err)
	}
	if !bytes.Equal(dec, secret) {
		t.Fatalf("decrypted mismatch: got %q, want %q", dec, secret)
	}

	if _, err := c2.Decrypt(enc1); err == nil {
		t.Fatal("expected wrong key decryption to fail")
	}

	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(enc1, aesGCMVersionPrefix))
	if err != nil {
		t.Fatalf("base64 decode error: %v", err)
	}
	raw[len(raw)-1] ^= 0x01
	tampered := aesGCMVersionPrefix + base64.StdEncoding.EncodeToString(raw)
	if _, err := c1.Decrypt(tampered); err == nil {
		t.Fatal("expected tampered ciphertext decryption to fail")
	}
}

func TestPasswordAndTokenHelpers(t *testing.T) {
	hash, err := HashPassword("correct-horse-battery")
	if err != nil {
		t.Fatalf("HashPassword error: %v", err)
	}
	ok, err := VerifyPassword("correct-horse-battery", hash)
	if err != nil || !ok {
		t.Fatalf("expected password verification success, ok=%v err=%v", ok, err)
	}
	ok, err = VerifyPassword("wrong-password", hash)
	if err != nil || ok {
		t.Fatalf("expected wrong password rejection, ok=%v err=%v", ok, err)
	}

	raw, hexDigest, prefix, err := GenerateRandomToken("sk-air-", 32)
	if err != nil {
		t.Fatalf("GenerateRandomToken error: %v", err)
	}
	if !strings.HasPrefix(raw, "sk-air-") || len(prefix) != 12 || len(hexDigest) != 64 {
		t.Fatalf("unexpected token output raw=%q prefix=%q hexLen=%d", raw, prefix, len(hexDigest))
	}
	if HashTokenHex(raw) != hexDigest {
		t.Fatal("HashTokenHex mismatch")
	}
}
