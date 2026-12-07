package reconcile

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"
)

// LeafBundle is the material mounted into a Worker Pod.
// It contains ONLY the attempt-scoped leaf cert/key and CA trust cert—never the CA private key.
type LeafBundle struct {
	AttemptID  string
	Fence      int64
	PodUID     string
	Serial     string
	CertPEM    string
	LeafKeyPEM string
	TrustCAPEM string
	ExpiresAt  time.Time
}

// LeafIssuer is an in-process test CA that issues, renews, and revokes short-lived
// attempt-scoped mTLS leaf certificates (Task 89).
type LeafIssuer struct {
	caCert *x509.Certificate
	caKey  *ecdsa.PrivateKey
	caPEM  string

	mu      sync.Mutex
	nextSeq int64
	revoked map[string]bool
	active  map[string]LeafBundle // attemptID -> latest bundle
}

// NewLeafIssuer creates a fresh ECDSA P-256 test CA.
func NewLeafIssuer() (*LeafIssuer, error) {
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "omo-test-ca", Organization: []string{"omo"}},
		NotBefore:             now.Add(-time.Minute),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	caCert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	caPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	return &LeafIssuer{
		caCert:  caCert,
		caKey:   caKey,
		caPEM:   caPEM,
		nextSeq: 100,
		revoked: make(map[string]bool),
		active:  make(map[string]LeafBundle),
	}, nil
}

// CAPrivateKeyPEM returns the issuing CA private key PEM (control-plane internal only; used in tests to prove non-leakage).
func (i *LeafIssuer) CAPrivateKeyPEM() string {
	der, _ := x509.MarshalECPrivateKey(i.caKey)
	return string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
}

// Issue mints a short-lived leaf certificate bound to (attemptID, fence, podUID).
func (i *LeafIssuer) Issue(attemptID string, fence int64, podUID string, ttl time.Duration) (LeafBundle, error) {
	b, err := i.issue(attemptID, fence, podUID, ttl)
	if err != nil {
		return LeafBundle{}, err
	}
	i.mu.Lock()
	i.active[attemptID] = b
	i.mu.Unlock()
	return b, nil
}

// IssueUnbound mints the initial dispatch leaf before a Pod UID exists.
// It is not retained for renewal: the attempt Secret owns this material.
func (i *LeafIssuer) IssueUnbound(attemptID string, fence int64) (LeafBundle, error) {
	return i.issue(attemptID, fence, "", 0)
}

func (i *LeafIssuer) issue(attemptID string, fence int64, podUID string, ttl time.Duration) (LeafBundle, error) {
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return LeafBundle{}, err
	}

	i.mu.Lock()
	i.nextSeq++
	serialNum := i.nextSeq
	i.mu.Unlock()

	now := time.Now().UTC()
	exp := now.Add(ttl)
	cn := fmt.Sprintf("attempt:%s:fence:%d:uid:%s", attemptID, fence, podUID)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serialNum),
		Subject:      pkix.Name{CommonName: cn},
		NotBefore:    now.Add(-5 * time.Second),
		NotAfter:     exp,
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, i.caCert, &leafKey.PublicKey, i.caKey)
	if err != nil {
		return LeafBundle{}, err
	}
	leafKeyDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		return LeafBundle{}, err
	}

	return LeafBundle{
		AttemptID:  attemptID,
		Fence:      fence,
		PodUID:     podUID,
		Serial:     fmt.Sprintf("%d", serialNum),
		CertPEM:    string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		LeafKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: leafKeyDER})),
		TrustCAPEM: i.caPEM,
		ExpiresAt:  exp,
	}, nil
}

// Renew issues a fresh leaf certificate with a new serial for the same (attempt, fence, uid).
func (i *LeafIssuer) Renew(attemptID string, ttl time.Duration) (LeafBundle, error) {
	i.mu.Lock()
	prev, ok := i.active[attemptID]
	i.mu.Unlock()
	if !ok {
		return LeafBundle{}, errors.New("reconcile: no active leaf cert to renew")
	}
	return i.Issue(prev.AttemptID, prev.Fence, prev.PodUID, ttl)
}

// Revoke marks a leaf certificate serial as revoked.
func (i *LeafIssuer) Revoke(serial string) {
	i.mu.Lock()
	i.revoked[serial] = true
	i.mu.Unlock()
}

// Verify checks that certPEM is signed by this CA, unexpired, unrevoked, and matches (attemptID, fence, podUID).
func (i *LeafIssuer) Verify(certPEM, attemptID string, fence int64, podUID string) error {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return errors.New("reconcile: invalid leaf cert PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return err
	}
	i.mu.Lock()
	isRevoked := i.revoked[cert.SerialNumber.String()]
	i.mu.Unlock()
	if isRevoked {
		return errors.New("reconcile: leaf certificate revoked")
	}
	pool := x509.NewCertPool()
	pool.AddCert(i.caCert)
	if _, err := cert.Verify(x509.VerifyOptions{
		Roots:     pool,
		KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}); err != nil {
		return err
	}
	wantCN := fmt.Sprintf("attempt:%s:fence:%d:uid:%s", attemptID, fence, podUID)
	if cert.Subject.CommonName != wantCN {
		return fmt.Errorf("reconcile: leaf CN mismatch: got %q want %q", cert.Subject.CommonName, wantCN)
	}
	return nil
}
