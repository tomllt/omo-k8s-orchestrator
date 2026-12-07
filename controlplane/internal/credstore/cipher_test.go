package credstore

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"testing"
)

func TestConfigFromEnv(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	for _, tc := range []struct {
		name, encoded string
		configured    bool
		valid         bool
	}{
		{name: "unset"},
		{name: "hex", encoded: hex.EncodeToString(key), configured: true, valid: true},
		{name: "base64", encoded: base64.StdEncoding.EncodeToString(key), configured: true, valid: true},
		{name: "unpadded base64", encoded: base64.RawStdEncoding.EncodeToString(key), configured: true, valid: true},
		{name: "short key", encoded: hex.EncodeToString(key[:16]), configured: true},
		{name: "malformed key", encoded: "not-a-key", configured: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CREDENTIAL_ENCRYPTION_KEY", tc.encoded)
			cfg, ok := ConfigFromEnv()
			if ok != tc.configured {
				t.Fatalf("configured = %t, want %t", ok, tc.configured)
			}
			if !ok {
				return
			}
			_, err := New(cfg)
			if (err == nil) != tc.valid {
				t.Fatalf("New validity = %t, want %t (err = %v)", err == nil, tc.valid, err)
			}
		})
	}
}

func TestCipherAuthenticatesCiphertext(t *testing.T) {
	c, err := New(Config{Key: hex.EncodeToString(bytes.Repeat([]byte{0x42}, 32))})
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("test credential")
	ref, err := c.Encrypt(secret)
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Decrypt(ref)
	if err != nil || !bytes.Equal(got, secret) {
		t.Fatalf("credential did not round-trip: %v", err)
	}
	other, err := c.Encrypt(secret)
	if err != nil || other == ref {
		t.Fatalf("second encryption did not produce new ciphertext: %v", err)
	}
	wrong, err := New(Config{Key: hex.EncodeToString(bytes.Repeat([]byte{0x43}, 32))})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wrong.Decrypt(ref); err == nil {
		t.Error("ciphertext accepted with a different key")
	}
	for _, ref := range []string{ref[:len(ref)-2], "test credential", ""} {
		if _, err := c.Decrypt(ref); err == nil {
			t.Error("malformed or truncated ciphertext accepted")
		}
	}
}
