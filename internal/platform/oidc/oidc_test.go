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
	"strings"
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

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if !strings.Contains(s, sub) {
			return false
		}
	}
	return true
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
	authURL, err := v.AuthorizationURL(context.Background(), "st1", "nc1", pkce, false)
	if err != nil || authURL == "" {
		t.Fatalf("auth URL failed: %v", err)
	}
	if !containsAll(authURL, "code_challenge_method=S256", "response_type=code") || strings.Contains(authURL, "code_challenge_method=plain") {
		t.Fatalf("auth URL must use PKCE S256 code flow: %q", authURL)
	}
	stepUpURL, err := v.AuthorizationURL(context.Background(), "st1", "nc1", pkce, true)
	if err != nil || !containsAll(stepUpURL, "prompt=login", "max_age=0") {
		t.Fatalf("step-up auth URL missing prompt=login/max_age=0: %q err=%v", stepUpURL, err)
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
	if p, err := da.Principal(RoleCoordinator); err != nil || p.Role != RoleCoordinator {
		t.Fatalf("unexpected dev principal: %+v err=%v", p, err)
	}
}

func TestOIDCHardeningAZPMFAMultiRoleAndLogout(t *testing.T) {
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
				EndSessionEndpoint:    srv.URL + "/logout",
			})
		case "/jwks":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{jwk}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	v, err := NewVerifier(Config{
		Issuer:                srv.URL,
		ClientID:              "sauti-console",
		RedirectURI:           "http://localhost:8080/auth/callback",
		PostLogoutRedirectURI: "http://localhost:8080/",
		RequireMFA:            true,
		AllowInsecureHTTP:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()

	multiAudNoAZP := signES256(t, priv,
		map[string]string{"alg": "ES256", "typ": "JWT", "kid": "k1"},
		map[string]any{
			"iss": srv.URL, "sub": "u1", "aud": []string{"sauti-console", "other-client"},
			"exp": now.Add(time.Hour).Unix(), "amr": []string{"pwd", "hwk"}, "sauti_role": "dpo",
		})
	if _, err := v.VerifyIDToken(context.Background(), multiAudNoAZP, ""); err == nil {
		t.Fatal("expected multi-aud missing azp rejection")
	}

	multiRole := signES256(t, priv,
		map[string]string{"alg": "ES256", "typ": "JWT", "kid": "k1"},
		map[string]any{
			"iss": srv.URL, "sub": "u1", "aud": "sauti-console",
			"exp": now.Add(time.Hour).Unix(), "amr": []string{"pwd", "hwk"},
			"realm_access": map[string]any{"roles": []string{"readonly_observer", "coordinator"}},
		})
	if _, err := v.VerifyIDToken(context.Background(), multiRole, ""); err == nil {
		t.Fatal("expected ambiguous multi-role rejection")
	}

	pwdOnly := signES256(t, priv,
		map[string]string{"alg": "ES256", "typ": "JWT", "kid": "k1"},
		map[string]any{
			"iss": srv.URL, "sub": "u1", "aud": "sauti-console",
			"exp": now.Add(time.Hour).Unix(), "amr": []string{"pwd"}, "sauti_role": "dpo",
		})
	if _, err := v.VerifyIDToken(context.Background(), pwdOnly, ""); err == nil {
		t.Fatal("expected RequireMFA rejection on password-only amr")
	}

	validTok := signES256(t, priv,
		map[string]string{"alg": "ES256", "typ": "JWT", "kid": "k1"},
		map[string]any{
			"iss": srv.URL, "sub": "u1", "aud": []string{"sauti-console", "other"}, "azp": "sauti-console",
			"sid": "sid-99", "auth_time": now.Add(-2 * time.Minute).Unix(),
			"exp": now.Add(time.Hour).Unix(), "acr": "aal2", "amr": []string{"pwd", "hwk"},
			"realm_access": map[string]any{"roles": []string{"dpo"}},
		})
	p, err := v.VerifyIDToken(context.Background(), validTok, "")
	if err != nil || p.Role != RoleDPO || p.SID != "sid-99" || p.ACR != "aal2" {
		t.Fatalf("expected valid MFA principal, got %+v err=%v", p, err)
	}

	endURL, err := v.EndSessionURL(context.Background())
	if err != nil || endURL == "" {
		t.Fatalf("EndSessionURL failed: %q err=%v", endURL, err)
	}

	bclValid := signES256(t, priv,
		map[string]string{"alg": "ES256", "typ": "logout+jwt", "kid": "k1"},
		map[string]any{
			"iss": srv.URL, "sub": "u1", "aud": "sauti-console", "iat": now.Unix(), "jti": "l1", "sid": "sid-99",
			"events": map[string]any{backchannelLogoutEvent: map[string]any{}},
		})
	lt, err := v.VerifyLogoutToken(context.Background(), bclValid)
	if err != nil || lt.SID != "sid-99" || lt.Subject != "u1" {
		t.Fatalf("VerifyLogoutToken failed: %+v err=%v", lt, err)
	}
	bclWithNonce := signES256(t, priv,
		map[string]string{"alg": "ES256", "typ": "logout+jwt", "kid": "k1"},
		map[string]any{
			"iss": srv.URL, "sub": "u1", "aud": "sauti-console", "iat": now.Unix(), "jti": "l2", "nonce": "",
			"events": map[string]any{backchannelLogoutEvent: map[string]any{}},
		})
	if _, err := v.VerifyLogoutToken(context.Background(), bclWithNonce); err == nil {
		t.Fatal("expected rejection for empty nonce claim in logout_token")
	}
	bclNoJTI := signES256(t, priv,
		map[string]string{"alg": "ES256", "typ": "logout+jwt", "kid": "k1"},
		map[string]any{
			"iss": srv.URL, "sub": "u1", "aud": "sauti-console", "iat": now.Unix(), "sid": "sid-99",
			"events": map[string]any{backchannelLogoutEvent: map[string]any{}},
		})
	if _, err := v.VerifyLogoutToken(context.Background(), bclNoJTI); err == nil {
		t.Fatal("expected rejection for missing jti in logout_token")
	}
	if satisfiesMFA("", []string{"swk"}, nil) {
		t.Fatal("swk alone must not satisfy MFA")
	}
	if satisfiesMFA("", []string{"otp"}, nil) || satisfiesMFA("", []string{"hwk"}, nil) {
		t.Fatal("single possession factor alone must not satisfy MFA")
	}
	if satisfiesMFA("", []string{"pwd", "user"}, nil) || satisfiesMFA("", []string{"hwk", "user"}, nil) {
		t.Fatal("user presence test must not count as a second MFA factor")
	}
	if satisfiesMFA("", []string{"pwd", "sms"}, nil) || satisfiesMFA("", []string{"pwd", "tel"}, nil) {
		t.Fatal("PSTN SMS/voice must not satisfy AAL2 MFA")
	}
	if !satisfiesMFA("", []string{"mfa"}, nil) {
		t.Fatal("explicit mfa claim must satisfy MFA")
	}
	if !satisfiesMFA("", []string{"pwd", "swk"}, nil) || !satisfiesMFA("", []string{"hwk", "fpt"}, nil) {
		t.Fatal("two independent factors must satisfy MFA")
	}
	if _, err := v.VerifyLogoutToken(context.Background(), bclWithNonce); err == nil {
		t.Fatal("expected logout_token with nonce rejection")
	}
	bclWrongTyp := signES256(t, priv,
		map[string]string{"alg": "ES256", "typ": "JWT", "kid": "k1"},
		map[string]any{
			"iss": srv.URL, "sub": "u1", "aud": "sauti-console", "iat": now.Unix(), "jti": "l3", "sid": "sid-99",
			"events": map[string]any{backchannelLogoutEvent: map[string]any{}},
		})
	if _, err := v.VerifyLogoutToken(context.Background(), bclWrongTyp); err == nil {
		t.Fatal("expected rejection for logout_token without typ logout+jwt")
	}
}

func TestOIDCRefusesPlainPKCEAndMismatchedAuthzIss(t *testing.T) {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Discovery{
			Issuer:                        srv.URL,
			AuthorizationEndpoint:         srv.URL + "/auth",
			TokenEndpoint:                 srv.URL + "/token",
			JWKSURI:                       srv.URL + "/jwks",
			CodeChallengeMethodsSupported: []string{"plain"},
			AuthorizationResponseIssParameterSupported: true,
		})
	}))
	defer srv.Close()
	v, err := NewVerifier(Config{
		Issuer: srv.URL, ClientID: "sauti-console", RedirectURI: "http://localhost:8080/auth/callback",
		AllowInsecureHTTP: true, RequirePKCES256: true, RequireAuthzIss: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := v.Discover(context.Background()); err == nil {
		t.Fatal("expected discovery without S256 to fail")
	}

	var okSrv *httptest.Server
	okSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(Discovery{
			Issuer:                        okSrv.URL,
			AuthorizationEndpoint:         okSrv.URL + "/auth",
			TokenEndpoint:                 okSrv.URL + "/token",
			JWKSURI:                       okSrv.URL + "/jwks",
			CodeChallengeMethodsSupported: []string{"S256"},
			AuthorizationResponseIssParameterSupported: true,
		})
	}))
	defer okSrv.Close()
	ok, err := NewVerifier(Config{
		Issuer: okSrv.URL, ClientID: "sauti-console", RedirectURI: "http://localhost:8080/auth/callback",
		AllowInsecureHTTP: true, RequirePKCES256: true, RequireAuthzIss: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ok.CheckAuthorizationIssuer(context.Background(), ""); err == nil {
		t.Fatal("expected missing iss rejection when required")
	}
	if err := ok.CheckAuthorizationIssuer(context.Background(), "https://evil.example"); err == nil {
		t.Fatal("expected mismatched iss rejection")
	}
	if err := ok.CheckAuthorizationIssuer(context.Background(), okSrv.URL); err != nil {
		t.Fatal(err)
	}
}

func FuzzSplitCompactJWSAndJWK(f *testing.F) {
	f.Add("eyJhbGciOiJFUzI1NiJ9.eyJzdWIiOiJ1MSJ9.AAAA")
	f.Add("not.a.valid.jwt")
	f.Add("")
	f.Fuzz(func(_ *testing.T, raw string) {
		hdr, _, _, _, err := splitCompactJWS(raw)
		if err == nil && len(hdr.JWK) > 0 {
			var k jwkKey
			if json.Unmarshal(hdr.JWK, &k) == nil {
				_, _ = parsePublicJWK(k)
				_, _ = jwkThumbprint(k)
			}
		}
	})
}

func FuzzDPoPVerifyProof(f *testing.F) {
	f.Add("eyJ0eXAiOiJkcG9wK2p3dCIsImFsZyI6IkVTMjU2In0.eyJodG0iOiJQT1NUIn0.AAAA")
	f.Add("")
	v := NewDPoPVerifier(60 * time.Second)
	req := httptest.NewRequest(http.MethodPost, "https://console.sauti.ug/sauti.v1.ConsoleService/GetBoardSnapshot", nil)
	f.Fuzz(func(_ *testing.T, proof string) {
		_, _ = v.VerifyProof(proof, req, "", "")
	})
}
