package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

func newPair(t *testing.T) (*Signer, *Verifier) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return NewSigner(priv), NewVerifier(pub)
}

func TestSignAndVerify(t *testing.T) {
	s, v := newPair(t)
	token, exp, err := s.Sign(Claims{Type: TypeAccess, SessionID: "s1", RegisteredClaims: jwt.RegisteredClaims{Subject: "acc1"}},
		[]string{AudienceAccount, AudienceSignaling}, AccessTokenLifetime)
	if err != nil {
		t.Fatal(err)
	}
	if time.Until(exp) < 14*time.Minute {
		t.Fatalf("expiry %v too early", exp)
	}
	for _, aud := range []string{AudienceAccount, AudienceSignaling} {
		c, err := v.Verify(token, TypeAccess, aud)
		if err != nil {
			t.Fatalf("verify for %s: %v", aud, err)
		}
		if c.Subject != "acc1" || c.SessionID != "s1" {
			t.Fatalf("claims %+v", c)
		}
	}
}

func TestRejectsWrongTypeAudienceExpiryAndKey(t *testing.T) {
	s, v := newPair(t)
	grant, _, _ := s.Sign(Claims{Type: TypeGrant, RegisteredClaims: jwt.RegisteredClaims{Subject: "acc1"}}, []string{AudienceSignaling}, GrantLifetime)

	if _, err := v.Verify(grant, TypeAccess, AudienceSignaling); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("grant accepted as access token: %v", err)
	}
	if _, err := v.Verify(grant, TypeGrant, AudienceAccount); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("grant accepted for the wrong audience: %v", err)
	}
	v.SetClock(func() time.Time { return time.Now().Add(2 * time.Minute) })
	if _, err := v.Verify(grant, TypeGrant, AudienceSignaling); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("expired grant accepted: %v", err)
	}
	_, other := newPair(t)
	if _, err := other.Verify(grant, TypeGrant, AudienceSignaling); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("token of an unknown key accepted: %v", err)
	}
	parts := strings.Split(grant, ".")
	tampered := parts[0] + "." + parts[1] + "x." + parts[2]
	if _, err := NewVerifier().Verify(tampered, TypeGrant, AudienceSignaling); err == nil {
		t.Fatal("tampered token accepted")
	}
}

func TestRejectsUnsignedToken(t *testing.T) {
	_, v := newPair(t)
	tok := jwt.NewWithClaims(jwt.SigningMethodNone, &Claims{Type: TypeAccess, RegisteredClaims: jwt.RegisteredClaims{
		Subject: "acc1", Issuer: Issuer, Audience: []string{AudienceAccount}, ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
	}})
	raw, _ := tok.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if _, err := v.Verify(raw, TypeAccess, AudienceAccount); err == nil {
		t.Fatal("alg=none token accepted")
	}
}

func TestKeyFilesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	priv, pub := filepath.Join(dir, "k.pem"), filepath.Join(dir, "k.pub.pem")
	if err := GenerateKeyFiles(priv, pub); err != nil {
		t.Fatal(err)
	}
	key, err := LoadPrivateKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	pubs, err := LoadPublicKeys(pub)
	if err != nil || len(pubs) != 1 {
		t.Fatalf("public keys %v %v", pubs, err)
	}
	token, _, _ := NewSigner(key).Sign(Claims{Type: TypeService, RegisteredClaims: jwt.RegisteredClaims{Subject: "pi-account-server"}}, []string{AudienceSignaling}, ServiceTokenLifetime)
	if _, err := NewVerifier(pubs...).Verify(token, TypeService, AudienceSignaling); err != nil {
		t.Fatal(err)
	}
}
