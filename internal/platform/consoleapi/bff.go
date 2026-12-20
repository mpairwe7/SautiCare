package consoleapi

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"sautihealth.com/sauti/internal/financing"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1/sautiv1connect"
	"sautihealth.com/sauti/internal/platform/oidc"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/reporting"
)

const (
	sessionTTL          = 12 * time.Hour
	pendingAuthTTL      = 5 * time.Minute
	maxPendingAuths     = 1024
	maxRequestBodyBytes = 1 << 20
)

type pendingAuth struct {
	nonce       string
	verifier    string
	bindingHash []byte
	exp         time.Time
}

type sessionHashKey struct{}
type responseControllerKey struct{}

func withSessionHash(ctx context.Context, h []byte) context.Context {
	return context.WithValue(ctx, sessionHashKey{}, h)
}

func sessionHashFromContext(ctx context.Context) ([]byte, bool) {
	h, ok := ctx.Value(sessionHashKey{}).([]byte)
	return h, ok && len(h) > 0
}

func withResponseController(ctx context.Context, rc *http.ResponseController) context.Context {
	return context.WithValue(ctx, responseControllerKey{}, rc)
}

func responseControllerFromContext(ctx context.Context) *http.ResponseController {
	rc, _ := ctx.Value(responseControllerKey{}).(*http.ResponseController)
	return rc
}

// ServerConfig wires the Console API HTTP server and BFF auth handlers.
type ServerConfig struct {
	Store                Store
	ReportingStore       ReportingStore
	PhoneOpener          PhoneOpener
	OIDC                 *oidc.Verifier
	DPoP                 *oidc.DPoPVerifier
	DevAuth              *oidc.DevAuthenticator
	Logger               *slog.Logger
	SecureCookies        bool
	AllowedOrigins       []string
	TileOrigin           string
	WebDir               string
	Gazetteer            location.File
	CostRates            financing.CostRates
	HasCostRates         bool
	StreamPollInterval   time.Duration
	StreamKeepAlive      time.Duration
	MaxConcurrentStreams int
	GeneralRPM           float64
	RevealRPM            float64
}

// NewHandler constructs the full Console API + BFF + optional static SPA handler.
func NewHandler(cfg ServerConfig) (http.Handler, error) {
	if cfg.Store == nil {
		return nil, errors.New("consoleapi: store is required")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.NewJSONHandler(io.Discard, nil))
	}
	if cfg.GeneralRPM <= 0 {
		cfg.GeneralRPM = 600
	}
	if cfg.RevealRPM <= 0 {
		cfg.RevealRPM = 10
	}
	svc := NewService(cfg)
	cookieName := "sauti_session"
	txCookieName := "sauti_oidc_tx"
	if cfg.SecureCookies {
		cookieName = "__Host-sauti_session"
		txCookieName = "__Host-sauti_oidc_tx"
	}
	b := &bff{
		cfg:           cfg,
		svc:           svc,
		cookieName:    cookieName,
		txCookieName:  txCookieName,
		pending:       map[string]pendingAuth{},
		generalLimit:  newRateLimiter(cfg.GeneralRPM, 120),
		loginLimit:    newRateLimiter(20, 10),
		revealLimiter: newRateLimiter(cfg.RevealRPM, 5),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /auth/login", b.handleLogin)
	mux.HandleFunc("GET /auth/callback", b.handleCallback)
	mux.HandleFunc("POST /auth/logout", b.handleLogout)
	mux.HandleFunc("GET /auth/session", b.handleSession)
	if cfg.DevAuth != nil {
		mux.HandleFunc("POST /auth/dev-login", b.handleDevLogin)
	}
	mux.HandleFunc("GET /api/v1/reports/moh-sp2.csv", b.requireAuth(b.handleMoHCSV))

	rpcMux := http.NewServeMux()
	connectServer := connect.NewServer(authInterceptor(b.revealLimiter))
	sautiv1connect.RegisterConsoleServiceHandler(connectServer, svc)
	connecthttp.Mount(rpcMux, connectServer, connecthttp.WithReadMaxBytes(maxRequestBodyBytes))
	mux.Handle("/sauti.v1.ConsoleService/", b.requireAuth(rpcMux.ServeHTTP))

	if strings.TrimSpace(cfg.WebDir) != "" {
		mux.Handle("/", spaHandler(cfg.WebDir))
	}

	csp := buildCSP(cfg.TileOrigin)
	return securityHeaders(b.wrapMiddleware(mux), csp, cfg.SecureCookies), nil
}

type bff struct {
	cfg           ServerConfig
	svc           *Service
	cookieName    string
	txCookieName  string
	mu            sync.Mutex
	pending       map[string]pendingAuth
	generalLimit  *rateLimiter
	loginLimit    *rateLimiter
	revealLimiter *rateLimiter
}

func (b *bff) wrapMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !b.generalLimit.allow("ip:" + clientIP(r)) {
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		if !csrfOriginCheck(r, b.cfg.AllowedOrigins) {
			http.Error(w, "cross-origin request rejected", http.StatusForbidden)
			return
		}
		if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
			r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

func (b *bff) setCookie(w http.ResponseWriter, name, value, cookiePath string, sameSite http.SameSite, exp time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure is true in production; false only on dev/test loopback HTTP
		Name:     name,
		Value:    value,
		Path:     cookiePath,
		HttpOnly: true,
		Secure:   b.cfg.SecureCookies,
		SameSite: sameSite,
		Expires:  exp,
		MaxAge:   maxAge,
	})
}

func (b *bff) handleLogin(w http.ResponseWriter, r *http.Request) {
	if b.cfg.OIDC == nil {
		http.Error(w, "OIDC is not configured", http.StatusServiceUnavailable)
		return
	}
	if !b.loginLimit.allow("login:" + clientIP(r)) {
		http.Error(w, "too many login attempts", http.StatusTooManyRequests)
		return
	}
	now := time.Now().UTC()
	b.mu.Lock()
	if len(b.pending) >= maxPendingAuths {
		for k, v := range b.pending {
			if now.After(v.exp) {
				delete(b.pending, k)
			}
		}
	}
	full := len(b.pending) >= maxPendingAuths
	b.mu.Unlock()
	if full {
		http.Error(w, "too many pending logins", http.StatusServiceUnavailable)
		return
	}
	state, err := oidc.RandomToken(24)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	nonce, err := oidc.RandomToken(24)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	bindingToken, err := oidc.RandomToken(24)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	pkce, err := oidc.NewPKCE()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	urlStr, err := b.cfg.OIDC.AuthorizationURL(r.Context(), state, nonce, pkce)
	if err != nil {
		b.cfg.Logger.Error("oidc authorization url failed", "err", err)
		http.Error(w, "identity provider unavailable", http.StatusBadGateway)
		return
	}
	exp := now.Add(pendingAuthTTL)
	b.mu.Lock()
	if len(b.pending) >= maxPendingAuths {
		b.mu.Unlock()
		http.Error(w, "too many pending logins", http.StatusServiceUnavailable)
		return
	}
	b.pending[state] = pendingAuth{
		nonce:       nonce,
		verifier:    pkce.Verifier,
		bindingHash: oidc.SessionHash(bindingToken),
		exp:         exp,
	}
	b.mu.Unlock()
	b.setCookie(w, b.txCookieName, bindingToken, "/", http.SameSiteLaxMode, exp, int(pendingAuthTTL.Seconds()))
	http.Redirect(w, r, urlStr, http.StatusFound)
}

func (b *bff) handleCallback(w http.ResponseWriter, r *http.Request) {
	if b.cfg.OIDC == nil {
		http.Error(w, "OIDC is not configured", http.StatusServiceUnavailable)
		return
	}
	defer b.setCookie(w, b.txCookieName, "", "/", http.SameSiteLaxMode, time.Time{}, -1)
	state := r.URL.Query().Get("state")
	if state != "" {
		b.mu.Lock()
		pa, ok := b.pending[state]
		delete(b.pending, state)
		b.mu.Unlock()
		if r.URL.Query().Get("error") != "" {
			http.Error(w, "authentication cancelled or denied", http.StatusUnauthorized)
			return
		}
		code := r.URL.Query().Get("code")
		if code == "" || !ok || time.Now().UTC().After(pa.exp) {
			http.Error(w, "invalid or expired state", http.StatusUnauthorized)
			return
		}
		txCookie, err := r.Cookie(b.txCookieName)
		if err != nil || txCookie.Value == "" ||
			subtle.ConstantTimeCompare(oidc.SessionHash(txCookie.Value), pa.bindingHash) != 1 {
			http.Error(w, "login transaction binding mismatch", http.StatusUnauthorized)
			return
		}
		tok, err := b.cfg.OIDC.ExchangeCode(r.Context(), code, pa.verifier)
		if err != nil {
			b.cfg.Logger.Warn("oidc code exchange failed", "err", err)
			http.Error(w, "authentication failed", http.StatusUnauthorized)
			return
		}
		principal, err := b.cfg.OIDC.VerifyIDToken(r.Context(), tok.IDToken, pa.nonce)
		if err != nil {
			b.cfg.Logger.Warn("oidc id_token verification failed", "err", err)
			http.Error(w, "authentication failed", http.StatusUnauthorized)
			return
		}
		if err := b.issueSession(r.Context(), w, r, principal); err != nil {
			if errors.Is(err, oidc.ErrUnauthenticated) {
				http.Error(w, "authentication failed", http.StatusUnauthorized)
				return
			}
			b.cfg.Logger.Error("session creation failed", "err", err)
			http.Error(w, "session error", http.StatusInternalServerError)
			return
		}
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	http.Error(w, "missing state", http.StatusBadRequest)
}

func (b *bff) handleDevLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Role string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	principal, err := b.cfg.DevAuth.Principal(oidc.Role(strings.TrimSpace(req.Role)))
	if err != nil {
		http.Error(w, "unknown role", http.StatusBadRequest)
		return
	}
	if err := b.issueSession(r.Context(), w, r, principal); err != nil {
		b.cfg.Logger.Error("dev session creation failed", "err", err)
		http.Error(w, "session error", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, sessionPayload(principal, true))
}

func (b *bff) issueSession(ctx context.Context, w http.ResponseWriter, r *http.Request, p oidc.Principal) error {
	rawToken, err := oidc.RandomToken(32)
	if err != nil {
		return err
	}
	dpopJKT := ""
	if b.cfg.DPoP != nil {
		proof := r.Header.Get("DPoP")
		jkt, err := b.cfg.DPoP.VerifyProof(proof, r, "", "")
		if err != nil {
			return fmt.Errorf("%w: %w", oidc.ErrUnauthenticated, err)
		}
		dpopJKT = jkt
	}
	now := time.Now().UTC()
	exp := now.Add(sessionTTL)
	if !p.ExpiresAt.IsZero() && p.ExpiresAt.Before(exp) {
		exp = p.ExpiresAt
	}
	if !exp.After(now) {
		return fmt.Errorf("%w: token already expired", oidc.ErrUnauthenticated)
	}
	if err := b.cfg.Store.ConsoleUpsertSession(ctx, oidc.SessionHash(rawToken), opstore.ConsoleSession{
		StaffID:     p.StaffID,
		Role:        string(p.Role),
		DisplayName: p.DisplayName,
		DPoPJKT:     dpopJKT,
		ExpiresAt:   exp,
	}); err != nil {
		return err
	}
	b.setCookie(w, b.cookieName, rawToken, "/", http.SameSiteStrictMode, exp, max(1, int(time.Until(exp).Seconds())))
	return nil
}

func (b *bff) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(b.cookieName); err == nil && c.Value != "" {
		if err := b.cfg.Store.ConsoleDeleteSession(r.Context(), oidc.SessionHash(c.Value)); err != nil {
			b.cfg.Logger.Error("session revocation failed during logout", "err", err)
			http.Error(w, "unable to revoke session; retry logout", http.StatusServiceUnavailable)
			return
		}
	}
	b.setCookie(w, b.cookieName, "", "/", http.SameSiteStrictMode, time.Time{}, -1)
	w.WriteHeader(http.StatusNoContent)
}

func (b *bff) authenticate(r *http.Request) (oidc.Principal, []byte, bool) {
	c, err := r.Cookie(b.cookieName)
	if err != nil || c.Value == "" {
		return oidc.Principal{}, nil, false
	}
	hash := oidc.SessionHash(c.Value)
	sess, ok, err := b.cfg.Store.ConsoleLookupSession(r.Context(), hash)
	if err != nil || !ok {
		return oidc.Principal{}, nil, false
	}
	role := oidc.Role(sess.Role)
	if !role.Valid() {
		return oidc.Principal{}, nil, false
	}
	if b.cfg.DPoP != nil {
		if sess.DPoPJKT == "" {
			return oidc.Principal{}, nil, false
		}
		if _, err := b.cfg.DPoP.VerifyProof(r.Header.Get("DPoP"), r, sess.DPoPJKT, ""); err != nil {
			return oidc.Principal{}, nil, false
		}
	}
	return oidc.Principal{
		StaffID:     sess.StaffID,
		Role:        role,
		DisplayName: sess.DisplayName,
		DPoPJKT:     sess.DPoPJKT,
		ExpiresAt:   sess.ExpiresAt,
	}, hash, true
}

func (b *bff) handleSession(w http.ResponseWriter, r *http.Request) {
	p, _, ok := b.authenticate(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"authenticated": false,
			"dev_auth":      b.cfg.DevAuth != nil,
		})
		return
	}
	writeJSON(w, http.StatusOK, sessionPayload(p, b.cfg.DevAuth != nil))
}

func (b *bff) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, hash, ok := b.authenticate(r)
		if !ok {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		ctx := withResponseController(
			withSessionHash(oidc.WithPrincipal(r.Context(), p), hash),
			http.NewResponseController(w),
		)
		next(w, r.WithContext(ctx))
	}
}

func (b *bff) handleMoHCSV(w http.ResponseWriter, r *http.Request) {
	p, ok := oidc.FromContext(r.Context())
	if !ok || !Authorize(p.Role, sautiv1connect.ConsoleServiceGetMoHReportProcedure) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	fyStr := r.URL.Query().Get("fy")
	if fyStr == "" {
		fyStr = defaultFY(time.Now().UTC()).String()
	}
	qStr := r.URL.Query().Get("quarter")
	minCell := reporting.DefaultMinCellSize
	if raw := r.URL.Query().Get("min_cell_size"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < reporting.DefaultMinCellSize {
			http.Error(w, "invalid min_cell_size", http.StatusBadRequest)
			return
		}
		minCell = v
	}
	rep, err := b.svc.buildMoHReport(r.Context(), fyStr, qStr, minCell)
	if err != nil {
		if errors.Is(err, errReportingUnavailable) {
			http.Error(w, "reporting store unavailable", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var buf bytes.Buffer
	if err := rep.WriteDHIS2CSV(&buf); err != nil {
		http.Error(w, "csv export failed", http.StatusInternalServerError)
		return
	}
	filename := "sauti-moh-sp2-" + rep.DHIS2Period + ".csv"
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(buf.Bytes())
}

func sessionPayload(p oidc.Principal, devAuth bool) map[string]any {
	return map[string]any{
		"authenticated": true,
		"staff_id":      p.StaffID.String(),
		"role":          string(p.Role),
		"display_name":  p.DisplayName,
		"expires_at":    p.ExpiresAt.UTC().Format(time.RFC3339),
		"dev_auth":      devAuth,
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func spaHandler(dir string) http.Handler {
	cleanRoot, err := filepath.Abs(dir)
	if err != nil {
		return http.NotFoundHandler()
	}
	root, err := os.OpenRoot(cleanRoot)
	if err != nil {
		return http.NotFoundHandler()
	}
	fs := http.FileServerFS(root.FS())
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.NotFound(w, r)
			return
		}
		cleanURLPath := path.Clean("/" + r.URL.Path)
		if strings.HasPrefix(cleanURLPath, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			fs.ServeHTTP(w, r)
			return
		}
		rel := strings.TrimPrefix(cleanURLPath, "/")
		if rel == "" {
			rel = "index.html"
		}
		if info, err := root.Stat(rel); err == nil && !info.IsDir() {
			if rel == "index.html" {
				w.Header().Set("Cache-Control", "no-cache")
			}
			fs.ServeHTTP(w, r)
			return
		}
		if filepath.Ext(r.URL.Path) != "" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFileFS(w, r, root.FS(), "index.html")
	})
}
