// Package oidc implements OpenID Connect discovery, JWKS-cached JWT verification,
// PKCE S256 helpers, optional RFC 9449 DPoP proof verification, and strict
// RBAC role mapping using only the Go standard library.
package oidc

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"uuid"
)

// Role enumerates the closed console RBAC role set enforced by API and SQL.
type Role string

const (
	RoleCoordinator      Role = "coordinator"
	RoleDPO              Role = "dpo"
	RolePI               Role = "pi"
	RoleMedicalDirector  Role = "medical_director"
	RoleReadonlyObserver Role = "readonly_observer"
)

var validRoles = []Role{
	RoleCoordinator, RoleDPO, RolePI, RoleMedicalDirector, RoleReadonlyObserver,
}

// Valid reports whether r is a recognised console role.
func (r Role) Valid() bool { return slices.Contains(validRoles, r) }

// Principal is the authenticated staff identity attached to a request context.
type Principal struct {
	StaffID       uuid.UUID
	Role          Role
	DisplayName   string
	Subject       string
	SID           string
	DPoPJKT       string
	AuthTime      time.Time
	ACR           string
	AMR           []string
	ExpiresAt     time.Time
	IdleExpiresAt time.Time
}

type ctxKey struct{}

// WithPrincipal stores p on ctx.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the authenticated Principal if present.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// ErrUnauthenticated indicates missing, expired, or invalid credentials.
var ErrUnauthenticated = errors.New("oidc: unauthenticated")

// PKCE holds an S256 verifier/challenge pair.
type PKCE struct {
	Verifier  string
	Challenge string
}

// NewPKCE generates a high-entropy S256 PKCE verifier and challenge.
func NewPKCE() (PKCE, error) {
	verifier, err := RandomToken(32)
	if err != nil {
		return PKCE{}, err
	}
	sum := sha256.Sum256([]byte(verifier))
	return PKCE{
		Verifier:  verifier,
		Challenge: base64.RawURLEncoding.EncodeToString(sum[:]),
	}, nil
}

// RandomToken returns nBytes of CSPRNG entropy encoded as base64url without padding.
func RandomToken(nBytes int) (string, error) {
	if nBytes < 16 {
		return "", errors.New("oidc: token length must be >= 16 bytes")
	}
	b := make([]byte, nBytes)
	if _, err := io.ReadFull(rand.Reader, b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// SessionHash hashes an opaque session cookie token for server-side storage.
func SessionHash(rawToken string) []byte {
	sum := sha256.Sum256([]byte(rawToken))
	return sum[:]
}

// Discovery holds the subset of OIDC metadata required for Authorization Code + PKCE.
type Discovery struct {
	Issuer                                     string   `json:"issuer"`
	AuthorizationEndpoint                      string   `json:"authorization_endpoint"`
	TokenEndpoint                              string   `json:"token_endpoint"`
	JWKSURI                                    string   `json:"jwks_uri"`
	EndSessionEndpoint                         string   `json:"end_session_endpoint"`
	CodeChallengeMethodsSupported              []string `json:"code_challenge_methods_supported"`
	AuthorizationResponseIssParameterSupported bool     `json:"authorization_response_iss_parameter_supported"`
}

// Config configures an OIDC verifier and BFF code-exchange client.
type Config struct {
	Issuer                string
	ClientID              string
	ClientSecret          string
	RedirectURI           string
	PostLogoutRedirectURI string
	Scopes                []string
	HTTPClient            *http.Client
	ClockSkew             time.Duration
	JWKSTTL               time.Duration
	// RequireMFA enforces at least one strong/MFA AMR or allowed ACR claim on ID tokens (NIST SP 800-63-4 AAL2+).
	RequireMFA  bool
	AllowedACRs []string
	// AllowInsecureHTTP permits http:// URLs; callers must keep it false in production.
	AllowInsecureHTTP bool
	// RequireAuthzIss requires the RFC 9207 iss parameter on the authorization
	// response. Production sets this; lab IdPs that omit iss stay usable.
	RequireAuthzIss bool
	// RequirePKCES256 refuses discovery metadata that advertises PKCE methods
	// without S256 (OAuth 2.1; RFC 9700).
	RequirePKCES256 bool
}

const jwksMinRefresh = 30 * time.Second

// Verifier discovers an OIDC provider, caches its JWKS, exchanges auth codes,
// and verifies ID/access JWTs.
type Verifier struct {
	cfg        Config
	httpClient *http.Client
	now        func() time.Time

	mu          sync.RWMutex
	discovery   *Discovery
	keys        map[string]crypto.PublicKey
	keysExp     time.Time
	lastRefresh time.Time
}

// NewVerifier validates cfg and constructs a Verifier.
func NewVerifier(cfg Config) (*Verifier, error) {
	if strings.TrimSpace(cfg.Issuer) == "" || strings.TrimSpace(cfg.ClientID) == "" {
		return nil, errors.New("oidc: issuer and client_id are required")
	}
	u, err := url.Parse(cfg.Issuer)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("oidc: invalid issuer URL %q", cfg.Issuer)
	}
	if u.Scheme != "https" && !cfg.AllowInsecureHTTP {
		return nil, errors.New("oidc: issuer must use https outside dev/test")
	}
	if strings.TrimSpace(cfg.RedirectURI) != "" {
		ru, err := url.Parse(cfg.RedirectURI)
		if err != nil || ru.Host == "" {
			return nil, fmt.Errorf("oidc: invalid redirect_uri %q", cfg.RedirectURI)
		}
		if ru.Scheme != "https" && !cfg.AllowInsecureHTTP {
			return nil, errors.New("oidc: redirect_uri must use https outside dev/test")
		}
	}
	if strings.TrimSpace(cfg.PostLogoutRedirectURI) != "" {
		pu, err := url.Parse(cfg.PostLogoutRedirectURI)
		if err != nil || pu.Host == "" {
			return nil, fmt.Errorf("oidc: invalid post_logout_redirect_uri %q", cfg.PostLogoutRedirectURI)
		}
		if pu.Scheme != "https" && !cfg.AllowInsecureHTTP {
			return nil, errors.New("oidc: post_logout_redirect_uri must use https outside dev/test")
		}
	}
	cfg.Issuer = strings.TrimRight(cfg.Issuer, "/")
	if cfg.ClockSkew <= 0 {
		cfg.ClockSkew = 30 * time.Second
	}
	if cfg.JWKSTTL <= 0 {
		cfg.JWKSTTL = 15 * time.Minute
	}
	if len(cfg.Scopes) == 0 {
		cfg.Scopes = []string{"openid", "profile", "email"}
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	return &Verifier{
		cfg:        cfg,
		httpClient: hc,
		now:        time.Now,
		keys:       map[string]crypto.PublicKey{},
	}, nil
}

// Discover fetches (or returns cached) OIDC provider metadata.
func (v *Verifier) Discover(ctx context.Context) (Discovery, error) {
	v.mu.RLock()
	d := v.discovery
	v.mu.RUnlock()
	if d != nil {
		return *d, nil
	}
	target := v.cfg.Issuer + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return Discovery{}, err
	}
	resp, err := v.httpClient.Do(req)
	if err != nil {
		return Discovery{}, fmt.Errorf("oidc: discovery fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Discovery{}, fmt.Errorf("oidc: discovery status %d", resp.StatusCode)
	}
	var out Discovery
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return Discovery{}, fmt.Errorf("oidc: decode discovery: %w", err)
	}
	if strings.TrimRight(out.Issuer, "/") != v.cfg.Issuer {
		return Discovery{}, fmt.Errorf("oidc: discovery issuer mismatch (%q != %q)", out.Issuer, v.cfg.Issuer)
	}
	if out.AuthorizationEndpoint == "" || out.TokenEndpoint == "" || out.JWKSURI == "" {
		return Discovery{}, errors.New("oidc: discovery missing required endpoints")
	}
	if v.cfg.RequirePKCES256 && len(out.CodeChallengeMethodsSupported) > 0 && !slices.Contains(out.CodeChallengeMethodsSupported, "S256") {
		return Discovery{}, errors.New("oidc: discovery does not advertise PKCE S256")
	}
	for name, ep := range map[string]string{
		"authorization_endpoint": out.AuthorizationEndpoint,
		"token_endpoint":         out.TokenEndpoint,
		"jwks_uri":               out.JWKSURI,
		"end_session_endpoint":   out.EndSessionEndpoint,
	} {
		if ep == "" {
			continue
		}
		eu, err := url.Parse(ep)
		if err != nil || eu.Host == "" || eu.User != nil {
			return Discovery{}, fmt.Errorf("oidc: invalid discovery %s", name)
		}
		if eu.Scheme != "https" && !v.cfg.AllowInsecureHTTP {
			return Discovery{}, fmt.Errorf("oidc: discovery %s must use https", name)
		}
	}
	v.mu.Lock()
	v.discovery = &out
	v.mu.Unlock()
	return out, nil
}

// AuthorizationURL builds the OIDC Authorization Code + PKCE redirect URL.
func (v *Verifier) AuthorizationURL(ctx context.Context, state, nonce string, pkce PKCE, stepUp bool) (string, error) {
	d, err := v.Discover(ctx)
	if err != nil {
		return "", err
	}
	u, err := url.Parse(d.AuthorizationEndpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("response_type", "code")
	q.Set("client_id", v.cfg.ClientID)
	q.Set("redirect_uri", v.cfg.RedirectURI)
	q.Set("scope", strings.Join(v.cfg.Scopes, " "))
	q.Set("state", state)
	q.Set("nonce", nonce)
	q.Set("code_challenge", pkce.Challenge)
	q.Set("code_challenge_method", "S256")
	if v.cfg.RequireMFA {
		acr := "aal2"
		if len(v.cfg.AllowedACRs) > 0 {
			acr = strings.Join(v.cfg.AllowedACRs, " ")
		}
		q.Set("acr_values", acr)
	}
	if stepUp {
		q.Set("prompt", "login")
		q.Set("max_age", "0")
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// CheckAuthorizationIssuer validates the RFC 9207 iss parameter on an
// authorization response. A present iss must match the configured issuer.
// Production also requires iss when the IdP advertises support, and always
// requires a matching iss when RequireAuthzIss is set.
func (v *Verifier) CheckAuthorizationIssuer(ctx context.Context, iss string) error {
	iss = strings.TrimSpace(iss)
	d, err := v.Discover(ctx)
	if err != nil {
		return err
	}
	required := v.cfg.RequireAuthzIss || d.AuthorizationResponseIssParameterSupported
	if iss == "" {
		if required {
			return fmt.Errorf("%w: missing authorization response iss", ErrUnauthenticated)
		}
		return nil
	}
	if iss != v.cfg.Issuer && strings.TrimRight(iss, "/") != v.cfg.Issuer {
		return fmt.Errorf("%w: authorization response iss mismatch", ErrUnauthenticated)
	}
	return nil
}

// EndSessionURL builds an OIDC RP-Initiated Logout URL when the IdP advertises
// end_session_endpoint. Returns empty string when unsupported.
func (v *Verifier) EndSessionURL(ctx context.Context) (string, error) {
	d, err := v.Discover(ctx)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(d.EndSessionEndpoint) == "" {
		return "", nil
	}
	u, err := url.Parse(d.EndSessionEndpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("client_id", v.cfg.ClientID)
	if strings.TrimSpace(v.cfg.PostLogoutRedirectURI) != "" {
		q.Set("post_logout_redirect_uri", v.cfg.PostLogoutRedirectURI)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// TokenResponse contains the tokens returned by the OIDC token endpoint.
type TokenResponse struct {
	AccessToken string `json:"access_token"`
	IDToken     string `json:"id_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
}

// ExchangeCode exchanges an authorization code + PKCE verifier for tokens.
func (v *Verifier) ExchangeCode(ctx context.Context, code, codeVerifier string) (TokenResponse, error) {
	d, err := v.Discover(ctx)
	if err != nil {
		return TokenResponse{}, err
	}
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {v.cfg.RedirectURI},
		"client_id":     {v.cfg.ClientID},
		"code_verifier": {codeVerifier},
	}
	if v.cfg.ClientSecret != "" {
		form.Set("client_secret", v.cfg.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.TokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return TokenResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := v.httpClient.Do(req)
	if err != nil {
		return TokenResponse{}, fmt.Errorf("oidc: token exchange: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return TokenResponse{}, fmt.Errorf("oidc: token endpoint status %d", resp.StatusCode)
	}
	var tr TokenResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&tr); err != nil {
		return TokenResponse{}, fmt.Errorf("oidc: decode token response: %w", err)
	}
	if tr.IDToken == "" {
		return TokenResponse{}, errors.New("oidc: token response missing id_token")
	}
	return tr, nil
}

type jwtHeader struct {
	Alg string          `json:"alg"`
	Typ string          `json:"typ"`
	Kid string          `json:"kid"`
	JWK json.RawMessage `json:"jwk"`
}

type jwkSet struct {
	Keys []jwkKey `json:"keys"`
}

type jwkKey struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
	D   string `json:"d"`
	P   string `json:"p"`
	Q   string `json:"q"`
}

type jwtClaims struct {
	Issuer          string          `json:"iss"`
	Subject         string          `json:"sub"`
	Audience        json.RawMessage `json:"aud"`
	AuthorizedParty string          `json:"azp"`
	ExpiresAt       int64           `json:"exp"`
	NotBefore       int64           `json:"nbf"`
	IssuedAt        int64           `json:"iat"`
	AuthTime        int64           `json:"auth_time"`
	Nonce           string          `json:"nonce"`
	SessionID       string          `json:"sid"`
	ACR             string          `json:"acr"`
	AMR             []string        `json:"amr"`
	Name            string          `json:"name"`
	Preferred       string          `json:"preferred_username"`
	SautiRole       string          `json:"sauti_role"`
	RealmAccess     struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}

// LogoutToken carries verified OIDC Back-Channel Logout 1.0 revocation targets.
type LogoutToken struct {
	Issuer    string
	Subject   string
	SID       string
	JTI       string
	ExpiresAt time.Time
}

type logoutClaims struct {
	Issuer   string                     `json:"iss"`
	Subject  string                     `json:"sub"`
	Audience json.RawMessage            `json:"aud"`
	IssuedAt int64                      `json:"iat"`
	JTI      string                     `json:"jti"`
	SID      string                     `json:"sid"`
	Events   map[string]json.RawMessage `json:"events"`
}

const backchannelLogoutEvent = "http://schemas.openid.net/event/backchannel-logout"
const backchannelLogoutWindow = 10 * time.Minute

// VerifyLogoutToken verifies an OIDC Back-Channel Logout 1.0 logout_token JWT.
func (v *Verifier) VerifyLogoutToken(ctx context.Context, rawJWT string) (LogoutToken, error) {
	hdr, payload, signingInput, sig, err := splitCompactJWS(rawJWT)
	if err != nil {
		return LogoutToken{}, fmt.Errorf("%w: %w", ErrUnauthenticated, err)
	}
	if !allowedAlg(hdr.Alg) {
		return LogoutToken{}, fmt.Errorf("%w: unsupported alg %q", ErrUnauthenticated, hdr.Alg)
	}
	if !strings.EqualFold(strings.TrimSpace(hdr.Typ), "logout+jwt") {
		return LogoutToken{}, fmt.Errorf("%w: logout_token typ must be logout+jwt", ErrUnauthenticated)
	}
	pub, err := v.lookupKey(ctx, hdr.Kid)
	if err != nil {
		return LogoutToken{}, fmt.Errorf("%w: %w", ErrUnauthenticated, err)
	}
	if err := verifySignature(hdr.Alg, pub, signingInput, sig); err != nil {
		return LogoutToken{}, fmt.Errorf("%w: bad signature", ErrUnauthenticated)
	}
	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(payload, &rawMap); err != nil {
		return LogoutToken{}, fmt.Errorf("%w: bad claims", ErrUnauthenticated)
	}
	if _, hasNonce := rawMap["nonce"]; hasNonce {
		return LogoutToken{}, fmt.Errorf("%w: logout_token must not include nonce", ErrUnauthenticated)
	}
	var c logoutClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return LogoutToken{}, fmt.Errorf("%w: bad claims", ErrUnauthenticated)
	}
	iss := strings.TrimRight(c.Issuer, "/")
	if iss != v.cfg.Issuer {
		return LogoutToken{}, fmt.Errorf("%w: issuer mismatch", ErrUnauthenticated)
	}
	matched, _ := audienceContains(c.Audience, v.cfg.ClientID)
	if !matched {
		return LogoutToken{}, fmt.Errorf("%w: audience mismatch", ErrUnauthenticated)
	}
	now := v.now().UTC()
	iat := time.Unix(c.IssuedAt, 0).UTC()
	if c.IssuedAt <= 0 || iat.Before(now.Add(-backchannelLogoutWindow)) || iat.After(now.Add(v.cfg.ClockSkew)) {
		return LogoutToken{}, fmt.Errorf("%w: logout_token iat outside window", ErrUnauthenticated)
	}
	evRaw, ok := c.Events[backchannelLogoutEvent]
	if !ok || strings.TrimSpace(string(evRaw)) == "" || string(evRaw)[0] != '{' {
		return LogoutToken{}, fmt.Errorf("%w: missing backchannel-logout event claim", ErrUnauthenticated)
	}
	jti := strings.TrimSpace(c.JTI)
	if jti == "" {
		return LogoutToken{}, fmt.Errorf("%w: logout_token requires jti", ErrUnauthenticated)
	}
	if strings.TrimSpace(c.SID) == "" && strings.TrimSpace(c.Subject) == "" {
		return LogoutToken{}, fmt.Errorf("%w: logout_token requires sid or sub", ErrUnauthenticated)
	}
	return LogoutToken{
		Issuer:    iss,
		Subject:   strings.TrimSpace(c.Subject),
		SID:       strings.TrimSpace(c.SID),
		JTI:       jti,
		ExpiresAt: iat.Add(backchannelLogoutWindow + v.cfg.ClockSkew),
	}, nil
}

// VerifyIDToken validates signature, issuer, audience, azp, expiry, optional nonce,
// optional MFA/ACR assurance, and maps the claim set to a single closed console Role.
func (v *Verifier) VerifyIDToken(ctx context.Context, rawJWT, expectedNonce string) (Principal, error) {
	hdr, payload, signingInput, sig, err := splitCompactJWS(rawJWT)
	if err != nil {
		return Principal{}, fmt.Errorf("%w: %w", ErrUnauthenticated, err)
	}
	if !allowedAlg(hdr.Alg) {
		return Principal{}, fmt.Errorf("%w: unsupported alg %q", ErrUnauthenticated, hdr.Alg)
	}
	pub, err := v.lookupKey(ctx, hdr.Kid)
	if err != nil {
		return Principal{}, fmt.Errorf("%w: %w", ErrUnauthenticated, err)
	}
	if err := verifySignature(hdr.Alg, pub, signingInput, sig); err != nil {
		return Principal{}, fmt.Errorf("%w: bad signature", ErrUnauthenticated)
	}
	var c jwtClaims
	if err := json.Unmarshal(payload, &c); err != nil {
		return Principal{}, fmt.Errorf("%w: bad claims", ErrUnauthenticated)
	}
	if strings.TrimRight(c.Issuer, "/") != v.cfg.Issuer {
		return Principal{}, fmt.Errorf("%w: issuer mismatch", ErrUnauthenticated)
	}
	matched, audCount := audienceContains(c.Audience, v.cfg.ClientID)
	if !matched {
		return Principal{}, fmt.Errorf("%w: audience mismatch", ErrUnauthenticated)
	}
	if (audCount > 1 || c.AuthorizedParty != "") && c.AuthorizedParty != v.cfg.ClientID {
		return Principal{}, fmt.Errorf("%w: azp mismatch", ErrUnauthenticated)
	}
	now := v.now().UTC()
	if c.ExpiresAt <= 0 || now.After(time.Unix(c.ExpiresAt, 0).Add(v.cfg.ClockSkew)) {
		return Principal{}, fmt.Errorf("%w: token expired", ErrUnauthenticated)
	}
	if c.NotBefore > 0 && now.Before(time.Unix(c.NotBefore, 0).Add(-v.cfg.ClockSkew)) {
		return Principal{}, fmt.Errorf("%w: token not yet valid", ErrUnauthenticated)
	}
	if expectedNonce != "" && (c.Nonce == "" || c.Nonce != expectedNonce) {
		return Principal{}, fmt.Errorf("%w: nonce mismatch", ErrUnauthenticated)
	}
	if strings.TrimSpace(c.Subject) == "" {
		return Principal{}, fmt.Errorf("%w: missing sub", ErrUnauthenticated)
	}
	if v.cfg.RequireMFA && !satisfiesMFA(c.ACR, c.AMR, v.cfg.AllowedACRs) {
		return Principal{}, fmt.Errorf("%w: MFA assurance required (AAL2+)", ErrUnauthenticated)
	}
	role, err := resolveRole(c)
	if err != nil {
		return Principal{}, fmt.Errorf("%w: %w", ErrUnauthenticated, err)
	}
	display := strings.TrimSpace(c.Name)
	if display == "" {
		display = strings.TrimSpace(c.Preferred)
	}
	if display == "" {
		display = string(role)
	}
	if r := []rune(display); len(r) > 128 {
		display = string(r[:128])
	}
	var authTime time.Time
	if c.AuthTime > 0 {
		authTime = time.Unix(c.AuthTime, 0).UTC()
	}
	return Principal{
		StaffID:     subjectUUID(v.cfg.Issuer, c.Subject),
		Role:        role,
		DisplayName: display,
		Subject:     c.Subject,
		SID:         strings.TrimSpace(c.SessionID),
		AuthTime:    authTime,
		ACR:         strings.TrimSpace(c.ACR),
		AMR:         c.AMR,
		ExpiresAt:   time.Unix(c.ExpiresAt, 0).UTC(),
	}, nil
}

func satisfiesMFA(acr string, amr []string, allowedACRs []string) bool {
	if len(allowedACRs) > 0 && slices.Contains(allowedACRs, strings.TrimSpace(acr)) {
		return true
	}
	var knowledge, possession, inherence bool
	for _, m := range amr {
		switch strings.ToLower(strings.TrimSpace(m)) {
		case "mfa":
			return true
		case "pwd", "pin", "kba":
			knowledge = true
		case "hwk", "otp", "totp", "swk", "fido", "webauthn":
			// NIST SP 800-63B-4 treats PSTN SMS/voice (sms, tel) as a
			// restricted authenticator; it does not satisfy AAL2 here.
			possession = true
		case "fpt", "face", "iris", "retina", "vbm":
			inherence = true
		}
	}
	factors := 0
	if knowledge {
		factors++
	}
	if possession {
		factors++
	}
	if inherence {
		factors++
	}
	return factors >= 2
}

func (v *Verifier) lookupKey(ctx context.Context, kid string) (crypto.PublicKey, error) {
	v.mu.RLock()
	pub, ok := v.keys[kid]
	if !ok && kid == "" && len(v.keys) == 1 {
		for _, sole := range v.keys {
			pub, ok = sole, true
		}
	}
	now := v.now()
	fresh := now.Before(v.keysExp)
	cooled := now.Sub(v.lastRefresh) >= jwksMinRefresh || len(v.keys) == 0
	v.mu.RUnlock()
	if ok && fresh {
		return pub, nil
	}
	if !ok && !cooled {
		return nil, fmt.Errorf("unknown kid %q (jwks refresh throttled)", kid)
	}
	if err := v.refreshJWKS(ctx); err != nil {
		return nil, err
	}
	v.mu.RLock()
	defer v.mu.RUnlock()
	if kid != "" {
		pub, ok = v.keys[kid]
		if !ok {
			return nil, fmt.Errorf("unknown kid %q", kid)
		}
		return pub, nil
	}
	if len(v.keys) == 1 {
		for _, k := range v.keys {
			return k, nil
		}
	}
	return nil, errors.New("missing kid with multiple JWKS keys")
}

func (v *Verifier) refreshJWKS(ctx context.Context) error {
	d, err := v.Discover(ctx)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.JWKSURI, nil)
	if err != nil {
		return err
	}
	resp, err := v.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("jwks fetch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("jwks status %d", resp.StatusCode)
	}
	var set jwkSet
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&set); err != nil {
		return fmt.Errorf("jwks decode: %w", err)
	}
	next := make(map[string]crypto.PublicKey, len(set.Keys))
	for _, k := range set.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		pub, err := parsePublicJWK(k)
		if err != nil {
			continue
		}
		next[k.Kid] = pub
	}
	if len(next) == 0 {
		return errors.New("jwks contained no usable signing keys")
	}
	v.mu.Lock()
	v.keys = next
	v.lastRefresh = v.now()
	v.keysExp = v.lastRefresh.Add(v.cfg.JWKSTTL)
	v.mu.Unlock()
	return nil
}

func splitCompactJWS(raw string) (jwtHeader, []byte, []byte, []byte, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return jwtHeader{}, nil, nil, nil, errors.New("malformed compact JWS")
	}
	hdrBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return jwtHeader{}, nil, nil, nil, errors.New("invalid JWS header encoding")
	}
	var hdr jwtHeader
	if err := json.Unmarshal(hdrBytes, &hdr); err != nil {
		return jwtHeader{}, nil, nil, nil, errors.New("invalid JWS header JSON")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return jwtHeader{}, nil, nil, nil, errors.New("invalid JWS payload encoding")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return jwtHeader{}, nil, nil, nil, errors.New("invalid JWS signature encoding")
	}
	signingInput := []byte(parts[0] + "." + parts[1])
	return hdr, payload, signingInput, sig, nil
}

func allowedAlg(alg string) bool {
	switch alg {
	case "RS256", "ES256", "ES384", "EdDSA":
		return true
	default:
		return false
	}
}

func parsePublicJWK(k jwkKey) (crypto.PublicKey, error) {
	if k.D != "" || k.P != "" || k.Q != "" {
		return nil, errors.New("private key material rejected in JWK")
	}
	switch k.Kty {
	case "RSA":
		nb, err := base64.RawURLEncoding.DecodeString(k.N)
		if err != nil || len(nb) < 256 {
			return nil, errors.New("invalid RSA modulus")
		}
		eb, err := base64.RawURLEncoding.DecodeString(k.E)
		if err != nil || len(eb) == 0 {
			return nil, errors.New("invalid RSA exponent")
		}
		n := new(big.Int).SetBytes(nb)
		e := int(new(big.Int).SetBytes(eb).Int64())
		if e < 3 || e%2 == 0 {
			return nil, errors.New("invalid RSA exponent value")
		}
		return &rsa.PublicKey{N: n, E: e}, nil
	case "EC":
		var curve elliptic.Curve
		var coordSize int
		switch k.Crv {
		case "P-256":
			curve = elliptic.P256()
			coordSize = 32
		case "P-384":
			curve = elliptic.P384()
			coordSize = 48
		default:
			return nil, errors.New("unsupported EC curve")
		}
		xb, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(xb) > coordSize {
			return nil, errors.New("invalid EC X")
		}
		yb, err := base64.RawURLEncoding.DecodeString(k.Y)
		if err != nil || len(yb) > coordSize {
			return nil, errors.New("invalid EC Y")
		}
		sec1 := make([]byte, 1+2*coordSize)
		sec1[0] = 0x04
		copy(sec1[1+coordSize-len(xb):1+coordSize], xb)
		copy(sec1[1+2*coordSize-len(yb):], yb)
		return ecdsa.ParseUncompressedPublicKey(curve, sec1)
	case "OKP":
		if k.Crv != "Ed25519" {
			return nil, errors.New("unsupported OKP curve")
		}
		xb, err := base64.RawURLEncoding.DecodeString(k.X)
		if err != nil || len(xb) != ed25519.PublicKeySize {
			return nil, errors.New("invalid Ed25519 key")
		}
		return ed25519.PublicKey(xb), nil
	default:
		return nil, fmt.Errorf("unsupported kty %q", k.Kty)
	}
}

func verifySignature(alg string, pub crypto.PublicKey, signingInput, sig []byte) error {
	switch alg {
	case "RS256":
		rk, ok := pub.(*rsa.PublicKey)
		if !ok {
			return errors.New("expected RSA key")
		}
		h := sha256.Sum256(signingInput)
		return rsa.VerifyPKCS1v15(rk, crypto.SHA256, h[:], sig)
	case "ES256":
		ek, ok := pub.(*ecdsa.PublicKey)
		if !ok || ek.Curve != elliptic.P256() || len(sig) != 64 {
			return errors.New("expected P-256 key and 64-byte raw sig")
		}
		h := sha256.Sum256(signingInput)
		r := new(big.Int).SetBytes(sig[:32])
		s := new(big.Int).SetBytes(sig[32:])
		if !ecdsa.Verify(ek, h[:], r, s) {
			return errors.New("ES256 verify failed")
		}
		return nil
	case "ES384":
		ek, ok := pub.(*ecdsa.PublicKey)
		if !ok || ek.Curve != elliptic.P384() || len(sig) != 96 {
			return errors.New("expected P-384 key and 96-byte raw sig")
		}
		h := sha512.Sum384(signingInput)
		r := new(big.Int).SetBytes(sig[:48])
		s := new(big.Int).SetBytes(sig[48:])
		if !ecdsa.Verify(ek, h[:], r, s) {
			return errors.New("ES384 verify failed")
		}
		return nil
	case "EdDSA":
		ek, ok := pub.(ed25519.PublicKey)
		if !ok || len(sig) != ed25519.SignatureSize {
			return errors.New("expected Ed25519 key")
		}
		if !ed25519.Verify(ek, signingInput, sig) {
			return errors.New("EdDSA verify failed")
		}
		return nil
	default:
		return errors.New("unsupported alg")
	}
}

func audienceContains(raw json.RawMessage, want string) (bool, int) {
	if len(raw) == 0 {
		return false, 0
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return single == want, 1
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return slices.Contains(list, want), len(list)
	}
	return false, 0
}

func resolveRole(c jwtClaims) (Role, error) {
	if r := Role(strings.TrimSpace(c.SautiRole)); r != "" {
		if r.Valid() {
			return r, nil
		}
		return "", fmt.Errorf("unknown sauti_role %q", c.SautiRole)
	}
	var matched []Role
	for _, want := range validRoles {
		if slices.Contains(c.RealmAccess.Roles, string(want)) {
			matched = append(matched, want)
		}
	}
	if len(matched) == 1 {
		return matched[0], nil
	}
	if len(matched) > 1 {
		return "", fmt.Errorf("ambiguous console roles %v; assign exactly one role", matched)
	}
	return "", errors.New("no valid console role claim")
}

func subjectUUID(issuer, subject string) uuid.UUID {
	if u, err := uuid.Parse(subject); err == nil {
		return u
	}
	sum := sha256.Sum256([]byte("sauti-oidc-sub:" + issuer + "\x00" + subject))
	var b [16]byte
	copy(b[:], sum[:16])
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	return uuid.UUID(b)
}

// DevAuthenticator provides fixed non-production identities ONLY when
// SAUTI_ENV is dev or test and explicit opt-in is enabled.
type DevAuthenticator struct {
	profiles map[Role]Principal
}

// NewDevAuthenticator refuses to start when env == "production".
func NewDevAuthenticator(env string) (*DevAuthenticator, error) {
	if env == "production" {
		return nil, errors.New("oidc: dev authenticator is forbidden in production")
	}
	if env != "dev" && env != "test" {
		return nil, fmt.Errorf("oidc: dev authenticator requires dev or test env (got %q)", env)
	}
	makeP := func(r Role, name string) Principal {
		return Principal{
			StaffID:     subjectUUID("sauti-dev", string(r)),
			Role:        r,
			DisplayName: name,
			Subject:     "dev-" + string(r),
			ExpiresAt:   time.Now().UTC().Add(12 * time.Hour),
		}
	}
	return &DevAuthenticator{
		profiles: map[Role]Principal{
			RoleCoordinator:      makeP(RoleCoordinator, "Dev Coordinator"),
			RoleDPO:              makeP(RoleDPO, "Dev DPO"),
			RolePI:               makeP(RolePI, "Dev Principal Investigator"),
			RoleMedicalDirector:  makeP(RoleMedicalDirector, "Dev Medical Director"),
			RoleReadonlyObserver: makeP(RoleReadonlyObserver, "Dev Observer"),
		},
	}, nil
}

// Principal returns the dev identity for role (defaults to coordinator if empty).
func (d *DevAuthenticator) Principal(role Role) (Principal, error) {
	if role == "" {
		role = RoleCoordinator
	}
	p, ok := d.profiles[role]
	if !ok {
		return Principal{}, fmt.Errorf("oidc: unknown dev role %q", role)
	}
	p.AuthTime = time.Now().UTC()
	p.ExpiresAt = time.Now().UTC().Add(12 * time.Hour)
	return p, nil
}
