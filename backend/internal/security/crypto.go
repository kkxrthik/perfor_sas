package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"
)

var (
	// ErrEncryptionNotConfigured indicates no encryption key was provided.
	ErrEncryptionNotConfigured = errors.New("encryption key is not configured")
	// ErrDecryptionFailed indicates ciphertext could not be authenticated or decoded.
	ErrDecryptionFailed = errors.New("failed to decrypt protected payload")
)

// SecretCipher encrypts and decrypts sensitive configuration payloads using AES-256-GCM.
type SecretCipher struct {
	key []byte
}

// NewSecretCipher derives a 256-bit AES key from rawKey (must be at least 32 characters).
func NewSecretCipher(rawKey string) (*SecretCipher, error) {
	trimmed := strings.TrimSpace(rawKey)
	if trimmed == "" {
		return nil, ErrEncryptionNotConfigured
	}
	if len(trimmed) < 32 {
		return nil, errors.New("encryption key must be at least 32 characters")
	}

	sum := sha256.Sum256([]byte(trimmed))
	return &SecretCipher{key: sum[:]}, nil
}

// Encrypt encrypts plaintext with AES-256-GCM and returns a base64-encoded nonce+ciphertext string.
func (c *SecretCipher) Encrypt(plaintext []byte) (string, error) {
	if c == nil || len(c.key) != 32 {
		return "", ErrEncryptionNotConfigured
	}

	block, err := aes.NewCipher(c.key)
	if err != nil {
		return "", fmt.Errorf("create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create gcm: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}

	sealed := gcm.Seal(nonce, nonce, plaintext, nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt authenticates and decrypts a base64-encoded AES-256-GCM payload.
func (c *SecretCipher) Decrypt(encoded string) ([]byte, error) {
	if c == nil || len(c.key) != 32 {
		return nil, ErrEncryptionNotConfigured
	}

	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, ErrDecryptionFailed
	}

	block, err := aes.NewCipher(c.key)
	if err != nil {
		return nil, ErrDecryptionFailed
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, ErrDecryptionFailed
	}

	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return nil, ErrDecryptionFailed
	}

	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plaintext, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return nil, ErrDecryptionFailed
	}
	return plaintext, nil
}
