package secretbackup

import (
	"bytes"
	"strings"
	"testing"
)

func TestEncryptDecrypt(t *testing.T) {
	plain := []byte("DATABASE_URL=postgres://example\nMASTER_KEY=secret\n")
	enc, err := Encrypt(plain, "correct horse battery staple")
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if bytes.Contains(enc, []byte("MASTER_KEY")) {
		t.Fatal("plaintext leaked into ciphertext")
	}
	dec, err := Decrypt(enc, "correct horse battery staple")
	if err != nil {
		t.Fatalf("Decrypt: %v", err)
	}
	if !bytes.Equal(dec, plain) {
		t.Fatalf("round-trip mismatch: %q", dec)
	}
	if _, err := Decrypt(enc, "wrong passphrase"); err == nil {
		t.Fatal("wrong passphrase accepted")
	}
	tampered := append([]byte{}, enc...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := Decrypt(tampered, "correct horse battery staple"); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
	if _, err := Encrypt(plain, "short"); err == nil || !strings.Contains(err.Error(), "at least 8") {
		t.Fatalf("expected short passphrase rejection, got %v", err)
	}
}
