// Package openbao is the production crypto.KeyProvider: period keys live in
// OpenBao KV v2, wrapped by Transit, and are unwrapped only in process memory
// (ADR-0013). There is no on-disk production key file. The adapter fails
// closed when OpenBao is unconfigured, unreachable, sealed, or returns a key
// that is not 32 bytes.
package openbao

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/platform/egress"
	"sautihealth.com/sauti/internal/platform/env"
)

var (
	// ErrUnconfigured reports missing OpenBao address or credentials.
	ErrUnconfigured = errors.New("openbao: unconfigured")
	// ErrUnreachable reports a health, auth, KV or Transit call that did not succeed.
	ErrUnreachable = errors.New("openbao: unreachable or refused")
)

const (
	defaultKVMount      = "secret"
	defaultKVPath       = "sauti/operational/identifiers"
	defaultTransitMount = "transit"
	defaultTransitKey   = "sauti-identifiers"
	httpTimeout         = 10 * time.Second
	maxBody             = 1 << 20
)

// Config is the OpenBao client configuration. Production requires HTTPS and a
// non-loopback host. Tests may set AllowLoopback and supply HTTPClient.
type Config struct {
	Addr          string
	Token         string
	RoleID        string
	SecretID      string
	CACertFile    string
	KVMount       string
	KVPath        string
	TransitMount  string
	TransitKey    string
	Namespace     string
	Production    bool
	AllowLoopback bool
	HTTPClient    *http.Client
}

// Store unwraps operational identifier keys from OpenBao.
type Store struct {
	cfg    Config
	client *http.Client
	token  string

	mu     sync.Mutex
	byID   map[string]crypto.DataKey
	class  classKeys
	loaded bool
}

type classKeys struct {
	CurrentID  string
	PreviousID string
}

type kvSecret struct {
	CurrentID       string `json:"current_id"`
	CurrentWrapped  string `json:"current_wrapped"`
	PreviousID      string `json:"previous_id"`
	PreviousWrapped string `json:"previous_wrapped"`
}

// ProductionConfigFromEnv reads operator-injected OpenBao settings. Secrets
// themselves stay in OpenBao; this process only receives an address and a
// short-lived token or AppRole credentials (typically rendered by an agent).
func ProductionConfigFromEnv() (Config, error) {
	cfg := Config{
		Addr:          strings.TrimSpace(os.Getenv("SAUTI_OPENBAO_ADDR")),
		Token:         strings.TrimSpace(os.Getenv("SAUTI_OPENBAO_TOKEN")),
		RoleID:        strings.TrimSpace(os.Getenv("SAUTI_OPENBAO_ROLE_ID")),
		SecretID:      strings.TrimSpace(os.Getenv("SAUTI_OPENBAO_SECRET_ID")),
		CACertFile:    strings.TrimSpace(os.Getenv("SAUTI_OPENBAO_CACERT")),
		KVMount:       env.Default("SAUTI_OPENBAO_KV_MOUNT", defaultKVMount),
		KVPath:        env.Default("SAUTI_OPENBAO_KV_PATH", defaultKVPath),
		TransitMount:  env.Default("SAUTI_OPENBAO_TRANSIT_MOUNT", defaultTransitMount),
		TransitKey:    env.Default("SAUTI_OPENBAO_TRANSIT_KEY", defaultTransitKey),
		Namespace:     strings.TrimSpace(os.Getenv("SAUTI_OPENBAO_NAMESPACE")),
		Production:    true,
		AllowLoopback: false,
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) validate() error {
	if strings.TrimSpace(c.Addr) == "" {
		return fmt.Errorf("%w: SAUTI_OPENBAO_ADDR is required", ErrUnconfigured)
	}
	u, err := url.Parse(c.Addr)
	if err != nil || u.Host == "" || u.User != nil {
		return fmt.Errorf("%w: invalid SAUTI_OPENBAO_ADDR", ErrUnconfigured)
	}
	if c.Production && u.Scheme != "https" {
		return fmt.Errorf("%w: production OpenBao address must be https", ErrUnconfigured)
	}
	if u.Scheme != "https" && u.Scheme != "http" {
		return fmt.Errorf("%w: OpenBao address scheme %q", ErrUnconfigured, u.Scheme)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return fmt.Errorf("%w: OpenBao address missing host", ErrUnconfigured)
	}
	if c.Production && IsLabHost(host) && !c.AllowLoopback {
		return fmt.Errorf("%w: production OpenBao must not use lab host %q", ErrUnconfigured, host)
	}
	if strings.TrimSpace(c.Token) == "" && (strings.TrimSpace(c.RoleID) == "" || strings.TrimSpace(c.SecretID) == "") {
		return fmt.Errorf("%w: SAUTI_OPENBAO_TOKEN or AppRole role_id and secret_id required", ErrUnconfigured)
	}
	return nil
}

// IsLabHost reports loopback, unspecified, localhost and .local names,
// including a trailing DNS dot, IPv4 loopback aliases and IPv4-mapped IPv6.
func IsLabHost(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if host == "" {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && (ip.IsLoopback() || ip.IsUnspecified())
}

// OpenProduction loads the production adapter from the environment and
// confirms OpenBao is initialized, unsealed and serving the identifiers key.
func OpenProduction(ctx context.Context) (*Store, error) {
	cfg, err := ProductionConfigFromEnv()
	if err != nil {
		return nil, err
	}
	return Open(ctx, cfg)
}

// Open validates cfg, authenticates, checks health, and unwraps the current
// identifiers key so a missing secret cannot surface later as a decrypt error.
func Open(ctx context.Context, cfg Config) (*Store, error) {
	if cfg.KVMount == "" {
		cfg.KVMount = defaultKVMount
	}
	if cfg.KVPath == "" {
		cfg.KVPath = defaultKVPath
	}
	if cfg.TransitMount == "" {
		cfg.TransitMount = defaultTransitMount
	}
	if cfg.TransitKey == "" {
		cfg.TransitKey = defaultTransitKey
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	client := cfg.HTTPClient
	if client == nil {
		var err error
		client, err = newHTTPClient(cfg)
		if err != nil {
			return nil, err
		}
	}
	s := &Store{cfg: cfg, client: client, token: cfg.Token, byID: map[string]crypto.DataKey{}}
	if err := s.health(ctx); err != nil {
		return nil, err
	}
	if s.token == "" {
		if err := s.loginAppRole(ctx); err != nil {
			return nil, err
		}
	}
	if err := s.reload(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func newHTTPClient(cfg Config) (*http.Client, error) {
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if cfg.CACertFile != "" {
		pem, err := os.ReadFile(cfg.CACertFile)
		if err != nil {
			return nil, fmt.Errorf("%w: read CA cert: %w", ErrUnconfigured, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("%w: CA cert file contained no certificates", ErrUnconfigured)
		}
		tlsCfg.RootCAs = pool
	}
	base := http.DefaultTransport.(*http.Transport).Clone()
	base.Proxy = nil
	base.TLSClientConfig = tlsCfg
	u, err := url.Parse(cfg.Addr)
	if err != nil || u.Hostname() == "" {
		return nil, fmt.Errorf("%w: invalid OpenBao address", ErrUnconfigured)
	}
	host := strings.ToLower(u.Hostname())
	httpsOnly := cfg.Production || u.Scheme == "https"
	client := egress.NewClientWithTransport([]string{host}, httpTimeout, &destinationGuard{host: host, httpsOnly: httpsOnly, next: base})
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return fmt.Errorf("%w: OpenBao redirects are refused", ErrUnreachable)
	}
	return client, nil
}

// destinationGuard keeps credential-bearing OpenBao calls on the configured
// host and, when required, on HTTPS. Redirects are refused by CheckRedirect.
type destinationGuard struct {
	host      string
	httpsOnly bool
	next      http.RoundTripper
}

func (g *destinationGuard) RoundTrip(req *http.Request) (*http.Response, error) {
	host := strings.ToLower(req.URL.Hostname())
	if host != g.host {
		return nil, fmt.Errorf("%w: host %s is not the configured OpenBao destination", ErrUnreachable, host)
	}
	if g.httpsOnly && req.URL.Scheme != "https" {
		return nil, fmt.Errorf("%w: OpenBao requests must use https", ErrUnreachable)
	}
	return g.next.RoundTrip(req)
}

func (s *Store) health(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url("/v1/sys/health"), nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: health: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxBody))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: health status %d", ErrUnreachable, resp.StatusCode)
	}
	return nil
}

func (s *Store) loginAppRole(ctx context.Context) error {
	body, err := json.Marshal(map[string]string{
		"role_id":   s.cfg.RoleID,
		"secret_id": s.cfg.SecretID,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url("/v1/auth/approle/login"), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	s.applyNamespace(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("%w: approle login: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: approle login status %d", ErrUnreachable, resp.StatusCode)
	}
	var out struct {
		Auth struct {
			ClientToken string `json:"client_token"`
		} `json:"auth"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out); err != nil {
		return fmt.Errorf("%w: approle login decode: %w", ErrUnreachable, err)
	}
	if strings.TrimSpace(out.Auth.ClientToken) == "" {
		return fmt.Errorf("%w: approle login returned no token", ErrUnreachable)
	}
	s.token = out.Auth.ClientToken
	return nil
}

func (s *Store) reload(ctx context.Context) error {
	secret, err := s.readKV(ctx)
	if err != nil {
		return err
	}
	if strings.TrimSpace(secret.CurrentID) == "" || strings.TrimSpace(secret.CurrentWrapped) == "" {
		return fmt.Errorf("%w: identifiers secret missing current_id or current_wrapped", ErrUnreachable)
	}
	cur, err := s.unwrap(ctx, secret.CurrentWrapped)
	if err != nil {
		return err
	}
	next := map[string]crypto.DataKey{
		secret.CurrentID: {ID: secret.CurrentID, Key: cur},
	}
	prevID := strings.TrimSpace(secret.PreviousID)
	if prevID != "" {
		if prevID == strings.TrimSpace(secret.CurrentID) {
			return fmt.Errorf("%w: current_id and previous_id must be distinct", ErrUnreachable)
		}
		if strings.TrimSpace(secret.PreviousWrapped) == "" {
			return fmt.Errorf("%w: previous_id set without previous_wrapped", ErrUnreachable)
		}
		prev, err := s.unwrap(ctx, secret.PreviousWrapped)
		if err != nil {
			return err
		}
		next[prevID] = crypto.DataKey{ID: prevID, Key: prev}
	}
	s.mu.Lock()
	s.byID = next
	s.class = classKeys{CurrentID: secret.CurrentID, PreviousID: prevID}
	s.loaded = true
	s.mu.Unlock()
	return nil
}

func (s *Store) readKV(ctx context.Context) (kvSecret, error) {
	path := "/v1/" + strings.Trim(s.cfg.KVMount, "/") + "/data/" + strings.Trim(s.cfg.KVPath, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url(path), nil)
	if err != nil {
		return kvSecret{}, err
	}
	s.auth(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return kvSecret{}, fmt.Errorf("%w: kv read: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return kvSecret{}, fmt.Errorf("%w: kv read status %d", ErrUnreachable, resp.StatusCode)
	}
	var out struct {
		Data struct {
			Data kvSecret `json:"data"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out); err != nil {
		return kvSecret{}, fmt.Errorf("%w: kv decode: %w", ErrUnreachable, err)
	}
	return out.Data.Data, nil
}

func (s *Store) unwrap(ctx context.Context, wrapped string) ([]byte, error) {
	payload, err := json.Marshal(map[string]string{"ciphertext": wrapped})
	if err != nil {
		return nil, err
	}
	path := "/v1/" + strings.Trim(s.cfg.TransitMount, "/") + "/decrypt/" + url.PathEscape(s.cfg.TransitKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.url(path), bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	s.auth(req)
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: transit decrypt: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: transit decrypt status %d", ErrUnreachable, resp.StatusCode)
	}
	var out struct {
		Data struct {
			Plaintext string `json:"plaintext"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&out); err != nil {
		return nil, fmt.Errorf("%w: transit decode: %w", ErrUnreachable, err)
	}
	raw, err := base64.StdEncoding.DecodeString(out.Data.Plaintext)
	if err != nil {
		return nil, fmt.Errorf("%w: transit plaintext is not base64", ErrUnreachable)
	}
	if len(raw) != 32 {
		clear(raw)
		return nil, fmt.Errorf("%w: unwrapped key must be 32 bytes, got %d", ErrUnreachable, len(raw))
	}
	return raw, nil
}

// Current implements crypto.KeyProvider.
func (s *Store) Current(ctx context.Context, class string) (crypto.DataKey, error) {
	if class != crypto.ClassIdentifiers {
		return crypto.DataKey{}, fmt.Errorf("%w: class %s", crypto.ErrUnknownKey, class)
	}
	if err := s.ensure(ctx); err != nil {
		return crypto.DataKey{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.byID[s.class.CurrentID]
	if !ok {
		return crypto.DataKey{}, crypto.ErrUnknownKey
	}
	return cloneKey(k), nil
}

// Previous implements crypto.KeyProvider.
func (s *Store) Previous(ctx context.Context, class string) (crypto.DataKey, bool, error) {
	if class != crypto.ClassIdentifiers {
		return crypto.DataKey{}, false, fmt.Errorf("%w: class %s", crypto.ErrUnknownKey, class)
	}
	if err := s.ensure(ctx); err != nil {
		return crypto.DataKey{}, false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.class.PreviousID == "" {
		return crypto.DataKey{}, false, nil
	}
	k, ok := s.byID[s.class.PreviousID]
	if !ok {
		return crypto.DataKey{}, false, crypto.ErrUnknownKey
	}
	return cloneKey(k), true, nil
}

// ByID implements crypto.KeyProvider.
func (s *Store) ByID(ctx context.Context, id string) (crypto.DataKey, error) {
	if err := s.ensure(ctx); err != nil {
		return crypto.DataKey{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.byID[id]
	if !ok {
		return crypto.DataKey{}, crypto.ErrUnknownKey
	}
	return cloneKey(k), nil
}

func (s *Store) ensure(ctx context.Context) error {
	s.mu.Lock()
	loaded := s.loaded
	s.mu.Unlock()
	if loaded {
		return nil
	}
	return s.reload(ctx)
}

func cloneKey(k crypto.DataKey) crypto.DataKey {
	cp := make([]byte, len(k.Key))
	copy(cp, k.Key)
	return crypto.DataKey{ID: k.ID, Key: cp}
}

func (s *Store) url(path string) string {
	return strings.TrimRight(s.cfg.Addr, "/") + path
}

func (s *Store) auth(req *http.Request) {
	req.Header.Set("X-Vault-Token", s.token)
	s.applyNamespace(req)
}

func (s *Store) applyNamespace(req *http.Request) {
	if s.cfg.Namespace != "" {
		req.Header.Set("X-Vault-Namespace", s.cfg.Namespace)
	}
}
