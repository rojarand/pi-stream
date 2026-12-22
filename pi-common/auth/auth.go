// Package auth implements the pi-stream token format (docs/TECHNICAL_SPECIFICATION.md section 6.3):
// JWTs signed with Ed25519, issued by pi-account-server and verified offline by the other services.
package auth

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Token types (`typ` claim). A token is only accepted for the type it was issued for.
const (
	TypeAccess  = "access"
	TypeMachine = "machine"
	TypeGrant   = "grant"
	TypeService = "service"
)

// Issuer and audiences.
const (
	Issuer            = "pi-account-server"
	AudienceAccount   = "pi-account-server"
	AudienceSignaling = "pi-signaling-server"
)

// Token lifetimes.
const (
	AccessTokenLifetime  = 15 * time.Minute
	MachineTokenLifetime = 15 * time.Minute
	GrantLifetime        = 60 * time.Second
	ServiceTokenLifetime = 60 * time.Second
)

// Claims of every pi-stream token. Which optional fields are set depends on Type:
//
//	access:  sub = account ID, sid = session ID
//	machine: sub = machine ID, acc = owning account ID
//	grant:   sub = account ID, sid = viewer session ID, mid = machine ID, cid = camera ID, jti
//	service: sub = issuing service
type Claims struct {
	Type      string `json:"typ"`
	SessionID string `json:"sid,omitempty"`
	AccountID string `json:"acc,omitempty"`
	MachineID string `json:"mid,omitempty"`
	CameraID  string `json:"cid,omitempty"`
	jwt.RegisteredClaims
}

// Expiry returns the expiry time, or the zero time if the token has none.
func (c *Claims) Expiry() time.Time {
	if c.ExpiresAt == nil {
		return time.Time{}
	}
	return c.ExpiresAt.Time
}

// KeyID derives the `kid` header value from a public key.
func KeyID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:8])
}

// Signer issues tokens. Only pi-account-server holds one.
type Signer struct {
	key ed25519.PrivateKey
	kid string
	now func() time.Time
}

// NewSigner returns a signer for the given private key.
func NewSigner(key ed25519.PrivateKey) *Signer {
	return &Signer{key: key, kid: KeyID(key.Public().(ed25519.PublicKey)), now: time.Now}
}

// SetClock replaces the time source (tests).
func (s *Signer) SetClock(now func() time.Time) { s.now = now }

// Sign issues a token of the given type and lifetime. Issuer, audience, iat and exp are set here.
func (s *Signer) Sign(c Claims, audience []string, lifetime time.Duration) (string, time.Time, error) {
	now := s.now()
	exp := now.Add(lifetime)
	c.Issuer = Issuer
	c.Audience = audience
	c.IssuedAt = jwt.NewNumericDate(now)
	c.ExpiresAt = jwt.NewNumericDate(exp)
	t := jwt.NewWithClaims(jwt.SigningMethodEdDSA, &c)
	t.Header["kid"] = s.kid
	signed, err := t.SignedString(s.key)
	return signed, exp, err
}

// Verifier checks tokens offline against a set of public keys (several keys allow rotation).
type Verifier struct {
	keys map[string]ed25519.PublicKey
	now  func() time.Time
}

// NewVerifier returns a verifier accepting tokens signed by any of the keys.
func NewVerifier(keys ...ed25519.PublicKey) *Verifier {
	v := &Verifier{keys: map[string]ed25519.PublicKey{}, now: time.Now}
	for _, k := range keys {
		v.keys[KeyID(k)] = k
	}
	return v
}

// SetClock replaces the time source (tests).
func (v *Verifier) SetClock(now func() time.Time) { v.now = now }

// ErrInvalidToken is returned (wrapped) for every rejected token.
var ErrInvalidToken = errors.New("invalid token")

// Verify parses the token and checks signature, issuer, audience, expiry and type.
func (v *Verifier) Verify(token, wantType, audience string) (*Claims, error) {
	claims := &Claims{}
	_, err := jwt.ParseWithClaims(token, claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		key, ok := v.keys[kid]
		if !ok {
			return nil, fmt.Errorf("unknown key id %q", kid)
		}
		return key, nil
	},
		jwt.WithValidMethods([]string{jwt.SigningMethodEdDSA.Alg()}),
		jwt.WithIssuer(Issuer),
		jwt.WithAudience(audience),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithTimeFunc(v.now),
	)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	if claims.Type != wantType {
		return nil, fmt.Errorf("%w: type %q, want %q", ErrInvalidToken, claims.Type, wantType)
	}
	if claims.Subject == "" {
		return nil, fmt.Errorf("%w: no subject", ErrInvalidToken)
	}
	return claims, nil
}

// GenerateKeyFiles creates a new Ed25519 key pair and writes the private key (PKCS#8, mode 0600)
// and the public key (PKIX) as PEM files.
func GenerateKeyFiles(privatePath, publicPath string) error {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	privDER, err := x509.MarshalPKCS8PrivateKey(priv)
	if err != nil {
		return err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return err
	}
	if err := os.WriteFile(privatePath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privDER}), 0o600); err != nil {
		return err
	}
	return os.WriteFile(publicPath, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER}), 0o644)
}

// LoadPrivateKey reads a PEM PKCS#8 Ed25519 private key.
func LoadPrivateKey(path string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "PRIVATE KEY" {
		return nil, fmt.Errorf("%s: no PEM private key", path)
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	ed, ok := key.(ed25519.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("%s: not an Ed25519 key", path)
	}
	return ed, nil
}

// LoadPublicKeys reads one or more PEM PKIX Ed25519 public keys from a file.
func LoadPublicKeys(path string) ([]ed25519.PublicKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var keys []ed25519.PublicKey
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			break
		}
		if block.Type != "PUBLIC KEY" {
			continue
		}
		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		ed, ok := key.(ed25519.PublicKey)
		if !ok {
			return nil, fmt.Errorf("%s: not an Ed25519 key", path)
		}
		keys = append(keys, ed)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%s: no PEM public key", path)
	}
	return keys, nil
}
