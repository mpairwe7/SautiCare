package oidc

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DPoPVerifier validates RFC 9449 DPoP proof JWTs bound to HTTP method, target
// URI, fresh timestamp, and replay-protected JTI.
type DPoPVerifier struct {
	MaxAge              time.Duration
	TrustForwardedProto bool
	now                 func() time.Time

	mu   sync.Mutex
	seen map[string]time.Time
}

// NewDPoPVerifier returns a verifier with bounded JTI replay tracking.
func NewDPoPVerifier(maxAge time.Duration) *DPoPVerifier {
	if maxAge <= 0 {
		maxAge = 60 * time.Second
	}
	return &DPoPVerifier{
		MaxAge: maxAge,
		now:    time.Now,
		seen:   map[string]time.Time{},
	}
}

type dpopClaims struct {
	HTM string `json:"htm"`
	HTU string `json:"htu"`
	IAT int64  `json:"iat"`
	JTI string `json:"jti"`
	ATH string `json:"ath"`
}

// VerifyProof validates a DPoP proof header against req and returns the RFC 7638
// SHA-256 JWK thumbprint (jkt). If expectedJKT is non-empty, it must match.
func (d *DPoPVerifier) VerifyProof(proof string, req *http.Request, expectedJKT, accessToken string) (string, error) {
	if strings.TrimSpace(proof) == "" {
		return "", errors.New("dpop: missing proof header")
	}
	hdr, payload, signingInput, sig, err := splitCompactJWS(proof)
	if err != nil {
		return "", fmt.Errorf("dpop: %w", err)
	}
	if !strings.EqualFold(hdr.Typ, "dpop+jwt") {
		return "", fmt.Errorf("dpop: unexpected typ %q", hdr.Typ)
	}
	if !allowedAlg(hdr.Alg) {
		return "", fmt.Errorf("dpop: unsupported alg %q", hdr.Alg)
	}
	if len(hdr.JWK) == 0 {
		return "", errors.New("dpop: missing embedded jwk")
	}
	var jwk jwkKey
	if err := json.Unmarshal(hdr.JWK, &jwk); err != nil {
		return "", errors.New("dpop: invalid embedded jwk")
	}
	pub, err := parsePublicJWK(jwk)
	if err != nil {
		return "", fmt.Errorf("dpop: %w", err)
	}
	if err := verifySignature(hdr.Alg, pub, signingInput, sig); err != nil {
		return "", errors.New("dpop: invalid signature")
	}
	var c dpopClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return "", errors.New("dpop: invalid claims")
	}
	if !strings.EqualFold(c.HTM, req.Method) {
		return "", fmt.Errorf("dpop: htm mismatch (%q != %q)", c.HTM, req.Method)
	}
	wantHTU := d.canonicalHTU(req)
	if c.HTU != wantHTU {
		return "", fmt.Errorf("dpop: htu mismatch (%q != %q)", c.HTU, wantHTU)
	}
	now := d.now().UTC()
	iat := time.Unix(c.IAT, 0).UTC()
	if c.IAT <= 0 || iat.Before(now.Add(-d.MaxAge)) || iat.After(now.Add(d.MaxAge)) {
		return "", errors.New("dpop: iat outside accepted window")
	}
	if strings.TrimSpace(c.JTI) == "" || len(c.JTI) > 128 {
		return "", errors.New("dpop: invalid jti")
	}
	if accessToken != "" {
		sum := sha256.Sum256([]byte(accessToken))
		wantATH := base64.RawURLEncoding.EncodeToString(sum[:])
		if c.ATH != wantATH {
			return "", errors.New("dpop: ath mismatch")
		}
	}
	if strings.ContainsAny(jwk.X+jwk.Y+jwk.N+jwk.E, " \t\r\n") {
		return "", errors.New("dpop: whitespace forbidden in jwk fields")
	}
	jkt, err := jwkThumbprint(jwk)
	if err != nil {
		return "", err
	}
	if expectedJKT != "" && jkt != expectedJKT {
		return "", errors.New("dpop: thumbprint binding mismatch")
	}
	if !d.recordJTI(jkt+":"+c.JTI, now, iat.Add(2*d.MaxAge)) {
		return "", errors.New("dpop: replayed jti")
	}
	return jkt, nil
}

const maxSeenJTI = 8192

func (d *DPoPVerifier) recordJTI(key string, now, expiresAt time.Time) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if exp, exists := d.seen[key]; exists && !now.After(exp) {
		return false
	}
	if len(d.seen) >= maxSeenJTI {
		for k, exp := range d.seen {
			if now.After(exp) {
				delete(d.seen, k)
			}
		}
		if len(d.seen) >= maxSeenJTI {
			return false
		}
	}
	d.seen[key] = expiresAt
	return true
}

func (d *DPoPVerifier) canonicalHTU(req *http.Request) string {
	scheme := "https"
	if req.TLS == nil && (!d.TrustForwardedProto || !strings.EqualFold(req.Header.Get("X-Forwarded-Proto"), "https")) {
		scheme = "http"
	}
	return scheme + "://" + req.Host + req.URL.Path
}

// jwkThumbprint implements RFC 7638 canonical JSON member order per key type.
func jwkThumbprint(k jwkKey) (string, error) {
	var canonical string
	switch k.Kty {
	case "EC":
		canonical = fmt.Sprintf(`{"crv":%q,"kty":"EC","x":%q,"y":%q}`, k.Crv, k.X, k.Y)
	case "OKP":
		canonical = fmt.Sprintf(`{"crv":%q,"kty":"OKP","x":%q}`, k.Crv, k.X)
	case "RSA":
		canonical = fmt.Sprintf(`{"e":%q,"kty":"RSA","n":%q}`, k.E, k.N)
	default:
		return "", fmt.Errorf("dpop: unsupported jwk kty %q", k.Kty)
	}
	sum := sha256.Sum256([]byte(canonical))
	return base64.RawURLEncoding.EncodeToString(sum[:]), nil
}
