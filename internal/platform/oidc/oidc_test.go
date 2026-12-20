package oidc

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func signES256(t *testing.T, priv *ecdsa.PrivateKey, hdr, payload any) string {
	t.Helper()
	hb, _ := json.Marshal(hdr)
	pb, _ := json.Marshal(payload)
	in := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(pb)
	h := sha256.Sum256([]byte(in))
	r, s, err := ecdsa.Sign(rand.Reader, priv, h[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return in + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestOIDCVerifyAndPKCE(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x := base64.RawURLEncoding.EncodeToString(priv.X.FillBytes(make([]byte, 32)))
	y := base64.RawURLEncoding.EncodeToString(priv.Y.FillBytes(make([]byte, 32)))
	jwk := map[string]string{"kty": "EC", "crv": "P-256", "kid": "k1", "use": "sig", "alg": "ES256", "x": x, "y": y}

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(Discovery{
				Issuer:                srv.URL,
				AuthorizationEndpoint: srv.URL + "/auth",
				TokenEndpoint:         srv.URL + "/token",
				JWKSURI:               srv.URL + "/jwks",
			})
		case "/jwks":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{jwk}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	if _, err := NewVerifier(Config{Issuer: srv.URL, ClientID: "sauti-console"}); err == nil {
		t.Fatal("expected https requirement outside dev/test")
	}
	v, err := NewVerifier(Config{
		Issuer: srv.URL, ClientID: "sauti-console", RedirectURI: "http://localhost:8080/auth/callback", AllowInsecureHTTP: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	pkce, err := NewPKCE()
	if err != nil {
		t.Fatal(err)
	}
	authURL, err := v.AuthorizationURL(context.Background(), "st1", "nc1", pkce)
	if err != nil || authURL == "" {
		t.Fatalf("auth URL failed: %v", err)
	}

	now := time.Now().UTC()
	tok := signES256(t, priv,
		map[string]string{"alg": "ES256", "typ": "JWT", "kid": "k1"},
		map[string]any{
			"iss": srv.URL, "sub": "user-42", "aud": "sauti-console",
			"iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
			"nonce": "nc1", "name": "Grace", "sauti_role": "dpo",
		})
	p, err := v.VerifyIDToken(context.Background(), tok, "nc1")
	if err != nil {
		t.Fatalf("verify valid token: %v", err)
	}
	if p.Role != RoleDPO || p.DisplayName != "Grace" {
		t.Fatalf("unexpected principal: %+v", p)
	}
	if _, err := v.VerifyIDToken(context.Background(), tok, "wrong-nonce"); err == nil {
		t.Fatal("expected nonce mismatch rejection")
	}
	badAlg := signES256(t, priv,
		map[string]string{"alg": "none", "typ": "JWT", "kid": "k1"},
		map[string]any{"iss": srv.URL, "sub": "user-42", "aud": "sauti-console", "exp": now.Add(time.Hour).Unix(), "sauti_role": "dpo"})
	if _, err := v.VerifyIDToken(context.Background(), badAlg, ""); err == nil {
		t.Fatal("expected alg=none rejection")
	}
	// Empty kid must continue matching a single-key fresh JWKS cache.
	noKid := signES256(t, priv,
		map[string]string{"alg": "ES256", "typ": "JWT"},
		map[string]any{"iss": srv.URL, "sub": "user-42", "aud": "sauti-console", "exp": now.Add(time.Hour).Unix(), "sauti_role": "dpo"})
	if _, err := v.VerifyIDToken(context.Background(), noKid, ""); err != nil {
		t.Fatalf("expected single-key fallback for empty kid: %v", err)
	}
	if _, err := v.VerifyIDToken(context.Background(), noKid, ""); err != nil {
		t.Fatalf("expected repeated empty-kid call to avoid throttle: %v", err)
	}
}

func TestDPoPProofBindingAndReplay(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	jwk := map[string]string{
		"kty": "EC", "crv": "P-256",
		"x": base64.RawURLEncoding.EncodeToString(priv.X.FillBytes(make([]byte, 32))),
		"y": base64.RawURLEncoding.EncodeToString(priv.Y.FillBytes(make([]byte, 32))),
	}
	req := httptest.NewRequest(http.MethodPost, "http://console.test/sauti.v1.ConsoleService/RevealCallerPhone", nil)
	proof := signES256(t, priv,
		map[string]any{"alg": "ES256", "typ": "dpop+jwt", "jwk": jwk},
		map[string]any{
			"htm": "POST",
			"htu": "http://console.test/sauti.v1.ConsoleService/RevealCallerPhone",
			"iat": time.Now().UTC().Unix(),
			"jti": "jti-1",
		})
	v := NewDPoPVerifier(60 * time.Second)
	jkt, err := v.VerifyProof(proof, req, "", "")
	if err != nil || jkt == "" {
		t.Fatalf("expected valid DPoP proof, got jkt=%q err=%v", jkt, err)
	}
	if _, err := v.VerifyProof(proof, req, jkt, ""); err == nil {
		t.Fatal("expected replay rejection")
	}
	if _, err := v.VerifyProof(proof, req, "wrong-jkt", ""); err == nil {
		t.Fatal("expected thumbprint mismatch rejection")
	}
}

func TestDevAuthenticatorRefusesProduction(t *testing.T) {
	if _, err := NewDevAuthenticator("production"); err == nil {
		t.Fatal("DevAuthenticator MUST refuse production")
	}
	da, err := NewDevAuthenticator("dev")
	if err != nil {
		t.Fatal(err)
	}
	p, err := da.Principal(RoleCoordinator)
	if err != nil || p.Role != RoleCoordinator {
		t.Fatalf("unexpected dev principal: %+v err=%v", p, err)
	}
}
