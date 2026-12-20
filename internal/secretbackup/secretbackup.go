// Package secretbackup encrypts environment/MASTER_KEY configuration backups with a passphrase.
package secretbackup

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/argon2"
)

var magic = []byte("AIRS1")

const (
	saltLen   = 16
	nonceLen  = 12
	keyLen    = 32
	argonTime = 1
	argonMem  = 64 * 1024
	argonThr  = 2
)

// Encrypt encrypts plaintext with AES-256-GCM using an Argon2id-derived key.
func Encrypt(plaintext []byte, passphrase string) ([]byte, error) {
	if len(passphrase) < 8 {
		return nil, errors.New("passphrase must be at least 8 characters")
	}
	salt := make([]byte, saltLen)
	if _, err := io.ReadFull(rand.Reader, salt); err != nil {
		return nil, err
	}
	key := argon2.IDKey([]byte(passphrase), salt, argonTime, argonMem, argonThr, keyLen)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceLen)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	header := make([]byte, 0, len(magic)+saltLen+nonceLen)
	header = append(header, magic...)
	header = append(header, salt...)
	header = append(header, nonce...)
	ciphertext := gcm.Seal(nil, nonce, plaintext, header)
	return append(header, ciphertext...), nil
}

// Decrypt verifies and decrypts a file produced by Encrypt.
func Decrypt(data []byte, passphrase string) ([]byte, error) {
	headerLen := len(magic) + saltLen + nonceLen
	if len(data) < headerLen+16 || subtle.ConstantTimeCompare(data[:len(magic)], magic) != 1 {
		return nil, errors.New("invalid encrypted secret backup format")
	}
	salt := data[len(magic) : len(magic)+saltLen]
	nonce := data[len(magic)+saltLen : headerLen]
	key := argon2.IDKey([]byte(passphrase), salt, argonTime, argonMem, argonThr, keyLen)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce, data[headerLen:], data[:headerLen])
	if err != nil {
		return nil, fmt.Errorf("decrypt secret backup: %w", err)
	}
	return plain, nil
}
