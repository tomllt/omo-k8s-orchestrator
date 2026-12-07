package api_test

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"testing"

	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/api"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/credstore"
	"github.com/tomllt/omo-k8s-orchestrator/controlplane/internal/events"
)

func TestCredentialWriteEncryptsAndFingerprintsPlaintext(t *testing.T) {
	db, _ := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_c", "active", 2, "u1", "owner")
	c := newTestCredentialCipher(t)
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{CredentialCipher: c})
	const secret = "test credential"

	writeAndCheck := func(plaintext string) (cipherRef, fingerprint string) {
		t.Helper()
		resp := doJSON(t, srv, http.MethodPut, "/api/v1/projects/prj_c/credentials", api.Caller{UserID: "u1"}, nil,
			map[string]any{"name": "git_pat", "cipherRef": plaintext})
		if resp.Code != http.StatusOK {
			t.Fatalf("credential write: status = %d, want %d", resp.Code, http.StatusOK)
		}
		if err := db.Handle.QueryRow(`SELECT cipher_ref, fingerprint FROM project_credentials WHERE project_id = ? AND name = ?`,
			"prj_c", "git_pat").Scan(&cipherRef, &fingerprint); err != nil {
			t.Fatal(err)
		}
		if cipherRef == plaintext {
			t.Fatal("credential was stored in plaintext")
		}
		decrypted, err := c.Decrypt(cipherRef)
		if err != nil || string(decrypted) != plaintext {
			t.Fatalf("stored ciphertext did not decrypt to the submitted credential: %v", err)
		}
		sum := sha256.Sum256([]byte(plaintext))
		if want := hex.EncodeToString(sum[:]); fingerprint != want {
			t.Errorf("fingerprint = %s, want %s", fingerprint, want)
		}
		return cipherRef, fingerprint
	}

	firstCiphertext, first := writeAndCheck(secret)
	repeatCiphertext, repeat := writeAndCheck(secret)
	_, different := writeAndCheck("different test credential")
	if firstCiphertext == repeatCiphertext || first != repeat || first == different {
		t.Error("expected fresh ciphertext on repeat and a fingerprint that changes only when plaintext changes")
	}
}

func newTestCredentialCipher(t *testing.T) *credstore.Cipher {
	t.Helper()
	c, err := credstore.New(credstore.Config{Key: "4242424242424242424242424242424242424242424242424242424242424242"})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCredentialWriteRequiresEncryption(t *testing.T) {
	db, _ := newTestPlatform(t)
	seedUser(t, db, "u1", "u1@example.test")
	seedProjectWithMember(t, db, "prj_c", "active", 2, "u1", "owner")
	srv := api.NewServer(db.Handle, events.NewBroker(), api.ServerOptions{})

	resp := doJSON(t, srv, http.MethodPut, "/api/v1/projects/prj_c/credentials", api.Caller{UserID: "u1"}, nil,
		map[string]any{"name": "git_pat", "cipherRef": "test-secret"})
	if resp.Code != http.StatusServiceUnavailable {
		t.Errorf("credential write without cipher: status = %d, want %d", resp.Code, http.StatusServiceUnavailable)
	}
	var count int
	if err := db.Handle.QueryRow(`SELECT COUNT(*) FROM project_credentials`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Errorf("credential write without cipher stored %d rows, want 0", count)
	}
}
