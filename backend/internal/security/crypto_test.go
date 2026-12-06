package security

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestSecretCipherEncryptDecrypt(t *testing.T) {
	cipher, err := NewSecretCipher("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("NewSecretCipher() error: %v", err)
	}

	secret := []byte(`{"token":"super-secret-bearer-token"}`)
	encrypted, err := cipher.Encrypt(secret)
	if err != nil {
		t.Fatalf("Encrypt() error: %v", err)
	}
	if strings.Contains(encrypted, "super-secret-bearer-token") {
		t.Fatalf("ciphertext contained plaintext secret: %s", encrypted)
	}

	decrypted, err := cipher.Decrypt(encrypted)
	if err != nil {
		t.Fatalf("Decrypt() error: %v", err)
	}
	if !bytes.Equal(decrypted, secret) {
		t.Fatalf("decrypted = %q, want %q", decrypted, secret)
	}

	// Wrong key must fail authentication
	otherCipher, _ := NewSecretCipher("ffffffffffffffffffffffffffffffff")
	if _, err := otherCipher.Decrypt(encrypted); !errors.Is(err, ErrDecryptionFailed) {
		t.Fatalf("Decrypt() with wrong key = %v, want ErrDecryptionFailed", err)
	}
}

func TestSecretCipherValidation(t *testing.T) {
	if _, err := NewSecretCipher(""); !errors.Is(err, ErrEncryptionNotConfigured) {
		t.Fatalf("empty key error = %v, want ErrEncryptionNotConfigured", err)
	}
	if _, err := NewSecretCipher("too-short"); err == nil {
		t.Fatal("expected error for short key")
	}
}
