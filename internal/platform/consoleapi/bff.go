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
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"sautihealth.com/sauti/internal/financing"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1/sautiv1connect"
	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/oidc"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/reporting"
)

const (
	sessionTTL          = 12 * time.Hour
	defaultIdleTimeout  = 30 * time.Minute
	pendingAuthTTL      = 5 * time.Minute
	maxPendingAuths     = 1024
	maxRequestBodyBytes = 1 << 20
	maxCSPReportBytes   = 8 << 10
)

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

// SessionStore abstracts the dedicated op_session database surface for browser
// sessions and HA OIDC pending-auth transactions (ADR-0051).
type SessionStore interface {
	ConsoleUpsertSession(ctx context.Context, idHash []byte, sess opstore.ConsoleSession) error
	ConsoleLookupSession(ctx context.Context, idHash []byte, touch bool, idleTimeout time.Duration) (opstore.ConsoleSession, bool, error)
	ConsoleDeleteSession(ctx context.Context, idHash []byte) error
	ConsoleRevokeSessionsBySID(ctx context.Context, sid string) (int, error)
	ConsoleRevokeSessionsBySubject(ctx context.Context, subject string) (int, error)
	ConsolePutPendingAuth(ctx context.Context, stateHash []byte, pa opstore.ConsolePendingAuth, maxRows int32) error
	ConsoleConsumePendingAuth(ctx context.Context, stateHash []byte) (opstore.ConsolePendingAuth, bool, error)
	ConsoleApplyBackchannelLogout(ctx context.Context, issuer, jti, sid, subject string, expiresAt time.Time) (bool, int, error)
}

// ServerConfig wires the Console API HTTP server and BFF auth handlers.
type ServerConfig struct {
	Store                Store
	SessionStore         SessionStore
	ReportingStore       ReportingStore
	PhoneOpener          PhoneOpener
	OIDC                 *oidc.Verifier
	DPoP                 *oidc.DPoPVerifier
	DevAuth              *oidc.DevAuthenticator
	Metrics              *metrics.Registry
	Logger               *slog.Logger
	SecureCookies        bool
	AllowedOrigins       []string
	TrustedProxyCIDRs    []string
	TileOrigin           string
	WebDir               string
	Gazetteer            location.File
	CostRates            financing.CostRates
	HasCostRates         bool
	StreamPollInterval   time.Duration
	StreamKeepAlive      time.Duration
	SessionCheckInterval time.Duration
	SessionIdleTimeout   time.Duration
	StepUpMaxAge         time.Duration
	MaxConcurrentStreams int
	GeneralRPM           float64
	RevealRPM            float64
}

// NewHandler constructs the full Console API + BFF + optional static SPA handler.
func NewHandler(cfg ServerConfig) (http.Handler, error) {
	if cfg.Store == nil {
		return nil, errors.New("consoleapi: store is required")
	}
	if cfg.SessionStore == nil {
		ss, ok := cfg.Store.(SessionStore)
		if !ok {
			return nil, errors.New("consoleapi: session store is required")
		}
		cfg.SessionStore = ss
	}
	trustedNets, err := ParseTrustedProxies(cfg.TrustedProxyCIDRs)
	if err != nil {
		return nil, err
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
	if cfg.SessionIdleTimeout <= 0 {
		cfg.SessionIdleTimeout = defaultIdleTimeout
	}
	m := newConsoleMetrics(cfg.Metrics)
	svc := NewService(cfg)
	svc.metrics = m

	cookieName := "sauti_session"
	txCookieName := "sauti_oidc_tx"
	if cfg.SecureCookies {
		cookieName = "__Host-sauti_session"
		txCookieName = "__Host-sauti_oidc_tx"
	}
	b := &bff{
		cfg:           cfg,
		svc:           svc,
		metrics:       m,
		trustedNets:   trustedNets,
		cookieName:    cookieName,
		txCookieName:  txCookieName,
		generalLimit:  newRateLimiter(cfg.GeneralRPM, 120),
		loginLimit:    newRateLimiter(20, 10),
		revealLimiter: newRateLimiter(cfg.RevealRPM, 5),
		cspLimit:      newRateLimiter(60, 20),
	}

	browserMux := http.NewServeMux()
	browserMux.HandleFunc("GET /auth/login", b.handleLogin)
	browserMux.HandleFunc("GET /auth/callback", b.handleCallback)
	browserMux.HandleFunc("POST /auth/logout", b.handleLogout)
	browserMux.HandleFunc("GET /auth/session", b.handleSession)
	if cfg.DevAuth != nil {
		browserMux.HandleFunc("POST /auth/dev-login", b.handleDevLogin)
	}
	browserMux.HandleFunc("GET /api/v1/reports/moh-sp2.csv", b.requireAuth(true, b.handleMoHCSV))
	browserMux.HandleFunc("GET /api/v1/ops/snapshot", b.requireAuth(false, b.handleOpsSnapshot))
	browserMux.HandleFunc("POST /api/v1/csp-report", b.handleCSPReport)

	rpcMux := http.NewServeMux()
	connectServer := connect.NewServer(authInterceptor(b.revealLimiter, cfg.StepUpMaxAge, m))
	sautiv1connect.RegisterConsoleServiceHandler(connectServer, svc)
	connecthttp.Mount(rpcMux, connectServer, connecthttp.WithReadMaxBytes(maxRequestBodyBytes))
	browserMux.Handle("/sauti.v1.ConsoleService/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		touch := r.URL.Path != sautiv1connect.ConsoleServiceWatchBoardProcedure
		b.requireAuth(touch, rpcMux.ServeHTTP)(w, r)
	}))

	if strings.TrimSpace(cfg.WebDir) != "" {
		browserMux.Handle("/", spaHandler(cfg.WebDir))
	}

	rootMux := http.NewServeMux()
	rootMux.HandleFunc("POST /auth/backchannel-logout", b.handleBackchannelLogout)
	rootMux.Handle("/", b.browserCSRFMiddleware(browserMux))

	csp := buildCSP(cfg.TileOrigin)
	return securityHeaders(b.rateAndBodyMiddleware(rootMux), csp, cfg.SecureCookies), nil
}

type bff struct {
	cfg           ServerConfig
	svc           *Service
	metrics       *consoleMetrics
	trustedNets   []*net.IPNet
	cookieName    string
	txCookieName  string
	generalLimit  *rateLimiter
	loginLimit    *rateLimiter
	revealLimiter *rateLimiter
	cspLimit      *rateLimiter
}

func (b *bff) rateAndBodyMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !b.generalLimit.allow("ip:" + clientIP(r, b.trustedNets)) {
			if b.metrics != nil {
				b.metrics.rateLimited.Add(1)
			}
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
			r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

func (b *bff) browserCSRFMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !csrfOriginCheck(r, b.cfg.AllowedOrigins, b.trustedNets, b.cfg.SecureCookies) {
			if b.metrics != nil {
				b.metrics.authFailures.Add(1)
			}
			http.Error(w, "cross-origin request rejected", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (b *bff) setSessionCookie(w http.ResponseWriter, value string, exp time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     b.cookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteStrictMode,
		Expires:  exp,
		MaxAge:   maxAge,
	})
}

func (b *bff) setTxCookie(w http.ResponseWriter, value string, exp time.Time, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     b.txCookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		Expires:  exp,
		MaxAge:   maxAge,
	})
}

func (b *bff) handleLogin(w http.ResponseWriter, r *http.Request) {
	if b.cfg.OIDC == nil {
		http.Error(w, "OIDC is not configured", http.StatusServiceUnavailable)
		return
	}
	if !b.loginLimit.allow("login:" + clientIP(r, b.trustedNets)) {
		if b.metrics != nil {
			b.metrics.rateLimited.Add(1)
		}
		http.Error(w, "too many login attempts", http.StatusTooManyRequests)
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
	var urlStr string
	if r.URL.Query().Get("step_up") == "1" {
		urlStr, err = b.cfg.OIDC.AuthorizationURL(r.Context(), state, nonce, pkce, true)
	} else {
		urlStr, err = b.cfg.OIDC.AuthorizationURL(r.Context(), state, nonce, pkce, false)
	}
	if err != nil {
		b.cfg.Logger.Error("oidc authorization url failed", "err", err)
		http.Error(w, "identity provider unavailable", http.StatusBadGateway)
		return
	}
	exp := time.Now().UTC().Add(pendingAuthTTL)
	if err := b.cfg.SessionStore.ConsolePutPendingAuth(r.Context(), oidc.SessionHash(state), opstore.ConsolePendingAuth{
		Nonce:       nonce,
		Verifier:    pkce.Verifier,
		BindingHash: oidc.SessionHash(bindingToken),
		ExpiresAt:   exp,
	}, maxPendingAuths); err != nil {
		if errors.Is(err, opstore.ErrTooManyPendingAuths) {
			http.Error(w, "too many pending logins", http.StatusServiceUnavailable)
			return
		}
		b.cfg.Logger.Error("pending auth storage failed", "err", err)
		http.Error(w, "session error", http.StatusInternalServerError)
		return
	}
	b.setTxCookie(w, bindingToken, exp, int(pendingAuthTTL.Seconds()))
	http.Redirect(w, r, urlStr, http.StatusFound)
}

func (b *bff) handleCallback(w http.ResponseWriter, r *http.Request) {
	if b.cfg.OIDC == nil {
		http.Error(w, "OIDC is not configured", http.StatusServiceUnavailable)
		return
	}
	defer b.setTxCookie(w, "", time.Time{}, -1)
	state := r.URL.Query().Get("state")
	if state == "" {
		http.Error(w, "missing state", http.StatusBadRequest)
		return
	}
	pa, ok, err := b.cfg.SessionStore.ConsoleConsumePendingAuth(r.Context(), oidc.SessionHash(state))
	if err != nil {
		b.cfg.Logger.Error("pending auth lookup failed", "err", err)
		http.Error(w, "session error", http.StatusInternalServerError)
		return
	}
	if err := b.cfg.OIDC.CheckAuthorizationIssuer(r.Context(), r.URL.Query().Get("iss")); err != nil {
		if b.metrics != nil {
			b.metrics.authFailures.Add(1)
		}
		http.Error(w, "authentication failed", http.StatusUnauthorized)
		return
	}
	if r.URL.Query().Get("access_token") != "" || r.URL.Query().Get("id_token") != "" {
		if b.metrics != nil {
			b.metrics.authFailures.Add(1)
		}
		http.Error(w, "implicit or hybrid responses are refused", http.StatusUnauthorized)
		return
	}
	if r.URL.Query().Get("error") != "" {
		http.Error(w, "authentication cancelled or denied", http.StatusUnauthorized)
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" || !ok || time.Now().UTC().After(pa.ExpiresAt) {
		if b.metrics != nil {
			b.metrics.authFailures.Add(1)
		}
		http.Error(w, "invalid or expired state", http.StatusUnauthorized)
		return
	}
	txCookie, err := r.Cookie(b.txCookieName)
	if err != nil || txCookie.Value == "" ||
		subtle.ConstantTimeCompare(oidc.SessionHash(txCookie.Value), pa.BindingHash) != 1 {
		if b.metrics != nil {
			b.metrics.authFailures.Add(1)
		}
		http.Error(w, "login transaction binding mismatch", http.StatusUnauthorized)
		return
	}
	tok, err := b.cfg.OIDC.ExchangeCode(r.Context(), code, pa.Verifier)
	if err != nil {
		if b.metrics != nil {
			b.metrics.authFailures.Add(1)
		}
		b.cfg.Logger.Warn("oidc code exchange failed", "err", err)
		http.Error(w, "authentication failed", http.StatusUnauthorized)
		return
	}
	principal, err := b.cfg.OIDC.VerifyIDToken(r.Context(), tok.IDToken, pa.Nonce)
	if err != nil {
		if b.metrics != nil {
			b.metrics.authFailures.Add(1)
		}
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
}

func (b *bff) handleBackchannelLogout(w http.ResponseWriter, r *http.Request) {
	if b.cfg.OIDC == nil {
		http.Error(w, "OIDC is not configured", http.StatusServiceUnavailable)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form body", http.StatusBadRequest)
		return
	}
	rawTok := strings.TrimSpace(r.PostFormValue("logout_token"))
	if rawTok == "" {
		http.Error(w, "missing logout_token", http.StatusBadRequest)
		return
	}
	lt, err := b.cfg.OIDC.VerifyLogoutToken(r.Context(), rawTok)
	if err != nil {
		if b.metrics != nil {
			b.metrics.authFailures.Add(1)
		}
		b.cfg.Logger.Warn("oidc backchannel logout token rejected", "err", err)
		http.Error(w, "invalid logout_token", http.StatusBadRequest)
		return
	}
	recorded, _, err := b.cfg.SessionStore.ConsoleApplyBackchannelLogout(r.Context(), lt.Issuer, lt.JTI, lt.SID, lt.Subject, lt.ExpiresAt)
	if err != nil {
		b.cfg.Logger.Error("backchannel logout failed", "err", err)
		http.Error(w, "revocation error", http.StatusInternalServerError)
		return
	}
	if !recorded {
		if b.metrics != nil {
			b.metrics.authFailures.Add(1)
		}
		http.Error(w, "replayed logout_token", http.StatusBadRequest)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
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
	writeJSON(w, http.StatusOK, sessionPayload(principal, true, b.cfg.OIDC != nil))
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
	idleExp := now.Add(b.cfg.SessionIdleTimeout)
	if idleExp.After(exp) {
		idleExp = exp
	}
	if err := b.cfg.SessionStore.ConsoleUpsertSession(ctx, oidc.SessionHash(rawToken), opstore.ConsoleSession{
		StaffID:       p.StaffID,
		Role:          string(p.Role),
		DisplayName:   p.DisplayName,
		Subject:       p.Subject,
		SID:           p.SID,
		DPoPJKT:       dpopJKT,
		AuthTime:      p.AuthTime,
		ACR:           p.ACR,
		AMR:           p.AMR,
		ExpiresAt:     exp,
		IdleExpiresAt: idleExp,
	}); err != nil {
		return err
	}
	b.setSessionCookie(w, rawToken, exp, max(1, int(time.Until(exp).Seconds())))
	return nil
}

func (b *bff) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(b.cookieName); err == nil && c.Value != "" {
		if err := b.cfg.SessionStore.ConsoleDeleteSession(r.Context(), oidc.SessionHash(c.Value)); err != nil {
			b.cfg.Logger.Error("session revocation failed during logout", "err", err)
			http.Error(w, "unable to revoke session; retry logout", http.StatusServiceUnavailable)
			return
		}
	}
	b.setSessionCookie(w, "", time.Time{}, -1)
	if b.cfg.OIDC != nil {
		if endURL, err := b.cfg.OIDC.EndSessionURL(r.Context()); err == nil && endURL != "" {
			writeJSON(w, http.StatusOK, map[string]any{
				"logged_out":      true,
				"end_session_url": endURL,
			})
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (b *bff) authenticate(r *http.Request, touch bool) (oidc.Principal, []byte, bool) {
	c, err := r.Cookie(b.cookieName)
	if err != nil || c.Value == "" {
		return oidc.Principal{}, nil, false
	}
	hash := oidc.SessionHash(c.Value)
	sess, ok, err := b.cfg.SessionStore.ConsoleLookupSession(r.Context(), hash, touch, b.cfg.SessionIdleTimeout)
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
		StaffID:       sess.StaffID,
		Role:          role,
		DisplayName:   sess.DisplayName,
		Subject:       sess.Subject,
		SID:           sess.SID,
		DPoPJKT:       sess.DPoPJKT,
		AuthTime:      sess.AuthTime,
		ACR:           sess.ACR,
		AMR:           sess.AMR,
		ExpiresAt:     sess.ExpiresAt,
		IdleExpiresAt: sess.IdleExpiresAt,
	}, hash, true
}

func (b *bff) handleSession(w http.ResponseWriter, r *http.Request) {
	p, _, ok := b.authenticate(r, false)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]any{
			"authenticated": false,
			"dev_auth":      b.cfg.DevAuth != nil,
			"oidc":          b.cfg.OIDC != nil,
		})
		return
	}
	writeJSON(w, http.StatusOK, sessionPayload(p, b.cfg.DevAuth != nil, b.cfg.OIDC != nil))
}

func (b *bff) requireAuth(touch bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		p, hash, ok := b.authenticate(r, touch)
		if !ok {
			if b.metrics != nil {
				b.metrics.authFailures.Add(1)
			}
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

func sanitizeCSPDirective(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
	case "default-src", "script-src", "script-src-elem", "script-src-attr",
		"style-src", "style-src-elem", "style-src-attr",
		"img-src", "font-src", "connect-src", "media-src",
		"object-src", "child-src", "frame-src", "worker-src",
		"manifest-src", "base-uri", "form-action", "frame-ancestors",
		"require-trusted-types-for", "trusted-types", "upgrade-insecure-requests":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "other"
	}
}

func sanitizeCSPDisposition(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return ""
	case "enforce", "report":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return "other"
	}
}

func (b *bff) handleCSPReport(w http.ResponseWriter, r *http.Request) {
	if !b.cspLimit.allow("csp:" + clientIP(r, b.trustedNets)) {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	var payload struct {
		CSPReport struct {
			EffectiveDirective string `json:"effective-directive"`
			ViolatedDirective  string `json:"violated-directive"`
			Disposition        string `json:"disposition"`
		} `json:"csp-report"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, maxCSPReportBytes)).Decode(&payload); err == nil {
		if b.metrics != nil {
			b.metrics.cspReports.Add(1)
		}
		b.cfg.Logger.Warn("csp report received",
			"effective_directive", sanitizeCSPDirective(payload.CSPReport.EffectiveDirective),
			"violated_directive", sanitizeCSPDirective(payload.CSPReport.ViolatedDirective),
			"disposition", sanitizeCSPDisposition(payload.CSPReport.Disposition),
		)
	}
	w.WriteHeader(http.StatusNoContent)
}

func metricValue(reg *metrics.Registry, name string) float64 {
	if reg == nil {
		return 0
	}
	v, _ := reg.Value(name)
	return v
}

func (b *bff) handleOpsSnapshot(w http.ResponseWriter, r *http.Request) {
	p, ok := oidc.FromContext(r.Context())
	if !ok {
		http.Error(w, "authentication required", http.StatusUnauthorized)
		return
	}
	reg := b.cfg.Metrics
	out := map[string]any{
		"observed_only":           true,
		"modelled_health_impact":  false,
		"audit_pipeline_separate": true,
		"console": map[string]any{
			"rpc_requests":   metricValue(reg, "sauti_console_rpc_requests_total"),
			"rpc_errors":     metricValue(reg, "sauti_console_rpc_errors_total"),
			"http_requests":  metricValue(reg, "sauti_http_requests_total"),
			"http_errors":    metricValue(reg, "sauti_http_errors_total"),
			"active_streams": metricValue(reg, "sauti_console_active_streams"),
			"http_inflight":  metricValue(reg, "sauti_http_inflight"),
		},
	}
	if CanViewOpsSecurity(p.Role) {
		out["security"] = map[string]any{
			"auth_failures": metricValue(reg, "sauti_console_auth_failures_total"),
			"rate_limited":  metricValue(reg, "sauti_console_rate_limited_total"),
			"phone_reveals": metricValue(reg, "sauti_console_phone_reveals_total"),
		}
	}
	writeJSON(w, http.StatusOK, out)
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

func sessionPayload(p oidc.Principal, devAuth, oidcEnabled bool) map[string]any {
	out := map[string]any{
		"authenticated": true,
		"staff_id":      p.StaffID.String(),
		"role":          string(p.Role),
		"display_name":  p.DisplayName,
		"expires_at":    p.ExpiresAt.UTC().Format(time.RFC3339),
		"dev_auth":      devAuth,
		"oidc":          oidcEnabled,
	}
	if !p.IdleExpiresAt.IsZero() {
		out["idle_expires_at"] = p.IdleExpiresAt.UTC().Format(time.RFC3339)
	}
	if !p.AuthTime.IsZero() {
		out["auth_time"] = p.AuthTime.UTC().Format(time.RFC3339)
	}
	return out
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
