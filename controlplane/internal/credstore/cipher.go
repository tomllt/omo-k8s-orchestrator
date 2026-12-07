// Package credstore encrypts project credentials before persistence.
package credstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	keyEnv       = "CREDENTIAL_ENCRYPTION_KEY"
	keySize      = 32
	cipherPrefix = "v1:"
)

// Config holds the encoded AES-256 key.
type Config struct {
	Key string
}

// ConfigFromEnv reports whether a nonempty key is configured. New validates it.
func ConfigFromEnv() (Config, bool) {
	key := strings.TrimSpace(os.Getenv(keyEnv))
	return Config{Key: key}, key != ""
}

// Cipher encrypts and authenticates credentials with AES-256-GCM.
type Cipher struct {
	gcm cipher.AEAD
}

// New requires a base64- or hex-encoded 32-byte key.
func New(cfg Config) (*Cipher, error) {
	key, err := hex.DecodeString(cfg.Key)
	if err != nil || len(key) != keySize {
		key, err = base64.StdEncoding.DecodeString(cfg.Key)
		if err != nil {
			key, err = base64.RawStdEncoding.DecodeString(cfg.Key)
		}
	}
	if err != nil || len(key) != keySize {
		return nil, fmt.Errorf("credstore: %s must encode exactly %d bytes as base64 or hex", keyEnv, keySize)
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Cipher{gcm: gcm}, nil
}

// Encrypt returns a versioned reference containing a random nonce and ciphertext.
func (c *Cipher) Encrypt(plaintext []byte) (string, error) {
	nonce := make([]byte, c.gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("credstore: generate nonce: %w", err)
	}
	sealed := c.gcm.Seal(nonce, nonce, plaintext, nil)
	return cipherPrefix + base64.RawStdEncoding.EncodeToString(sealed), nil
}

// Decrypt authenticates the ciphertext before returning the credential.
func (c *Cipher) Decrypt(cipherRef string) ([]byte, error) {
	encoded, ok := strings.CutPrefix(cipherRef, cipherPrefix)
	if !ok {
		return nil, errors.New("credstore: unsupported credential ciphertext")
	}
	sealed, err := base64.RawStdEncoding.DecodeString(encoded)
	nonceSize := c.gcm.NonceSize()
	if err != nil || len(sealed) < nonceSize+c.gcm.Overhead() {
		return nil, errors.New("credstore: malformed credential ciphertext")
	}
	return c.gcm.Open(nil, sealed[:nonceSize], sealed[nonceSize:], nil)
}
