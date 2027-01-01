// Command console-api serves the Sauti Coordinator Console API (Connect RPC v2),
// OIDC/PKCE BFF session endpoints, audited caller phone reveal, DHIS2 CSV
// export, and optionally the built coordinator web application.
//
// Environment:
//
//	SAUTI_ENV                   dev | test | production
//	SAUTI_OP_DSN                operational store DSN, role op_console
//	SAUTI_OP_SESSION_DSN        operational store DSN, role op_session (dedicated session & pending-auth store)
//	SAUTI_OP_INTAKE_DSN         operational store DSN, role op_intake; required with ems_phoned_cases on, and not read otherwise (ADR-0073)
//	SAUTI_RULES_ROOT            directory that holds triage-rules/, for the same flag (default .)
//	SAUTI_OP_READONLY_DSN       optional operational store DSN, role op_readonly (for MoH SP II & financing reports)
//	SAUTI_HTTP_ADDR             API/web listener (default 127.0.0.1:8081)
//	SAUTI_ADMIN_ADDR            health and metrics listener (default 127.0.0.1:9104)
//	SAUTI_CONFIG_DIR            configuration directory (default config)
//	SAUTI_DEVKEYS_DIR           development key directory (refused in production)
//	SAUTI_CONSOLE_WEB_DIR       optional static SPA directory (e.g. web/console/dist)
//	SAUTI_CONSOLE_DEV_AUTH      true to enable /auth/dev-login (refused in production)
//	SAUTI_CONSOLE_ALLOWED_ORIGINS comma-separated CORS/CSRF allowed origins
//	SAUTI_TRUSTED_PROXY_CIDRS   comma-separated trusted reverse-proxy CIDRs/IPs for X-Forwarded-For/Proto
//	SAUTI_CONSOLE_TILE_ORIGIN   optional self-hosted tile/PMTiles origin for CSP connect-src
//	SAUTI_EMS_ANSWERS_URL       optional loopback address of ems-link's /answers (dev/test only; ADR-0064)
//	SAUTI_SESSION_IDLE_TIMEOUT  sliding idle session timeout (default 30m)
//	SAUTI_STEP_UP_MAX_AGE       max auth_time age for RevealCallerPhone / SuspendDispatch (default 15m in OIDC mode, 0 in dev)
//	SAUTI_OIDC_ISSUER           OIDC issuer URL (https required in production)
//	SAUTI_OIDC_CLIENT_ID        OIDC client ID
//	SAUTI_OIDC_CLIENT_SECRET    OIDC confidential client secret (required in production)
//	SAUTI_OIDC_REDIRECT_URI     OIDC redirect URI ending in /auth/callback
//	SAUTI_OIDC_POST_LOGOUT_URI  optional RP-Initiated Logout redirect URI
//	SAUTI_OIDC_REQUIRE_MFA      true to require AAL2+ MFA AMR/ACR claims on ID tokens (always on in production)
//	SAUTI_DPOP_ENABLED          true to verify optional RFC 9449 DPoP proofs
//	SAUTI_OPENBAO_ADDR          production OpenBao HTTPS address
//	SAUTI_OPENBAO_TOKEN         production OpenBao token (or AppRole role/secret)
//	SAUTI_OPENBAO_ROLE_ID       production AppRole role_id
//	SAUTI_OPENBAO_SECRET_ID     production AppRole secret_id
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/financing"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/platform/consoleapi"
	"sautihealth.com/sauti/internal/platform/devkeys"
	"sautihealth.com/sauti/internal/platform/egress"
	"sautihealth.com/sauti/internal/platform/emshttp"
	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/health"
	"sautihealth.com/sauti/internal/platform/lifecycle"
	"sautihealth.com/sauti/internal/platform/logging"
	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/obshttp"
	"sautihealth.com/sauti/internal/platform/oidc"
	"sautihealth.com/sauti/internal/platform/openbao"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/platform/wiring"
)

func main() {
	log := logging.Setup(os.Stderr)
	if err := run(log); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("console-api stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop, release := lifecycle.Signals()
	defer release()

	senv, err := env.Environment()
	if err != nil {
		return err
	}
	cfgDir := env.Default("SAUTI_CONFIG_DIR", "config")
	cfg, err := config.Load(os.DirFS(cfgDir))
	if err != nil {
		return err
	}
	devAuthFlag := strings.EqualFold(env.Default("SAUTI_CONSOLE_DEV_AUTH", "false"), "true")
	if senv == "production" {
		if devAuthFlag {
			return errors.New("console-api: SAUTI_CONSOLE_DEV_AUTH is forbidden in production")
		}
		if env.Default("SAUTI_EMS_ANSWERS_URL", "") != "" {
			return errors.New("console-api: SAUTI_EMS_ANSWERS_URL is forbidden in production: the link with 912 is a draft")
		}
		if cfg.Flags.EMSPhonedCases {
			return errors.New("console-api: ems_phoned_cases is refused in production: a case is sealed with intake's keys, and OpenBao does not hold them yet")
		}
		if err := cfg.ProductionReady(); err != nil {
			return err
		}
		if err := checkProductionOIDC(); err != nil {
			return err
		}
		if err := checkProductionOpenBao(); err != nil {
			return err
		}
		for _, key := range []string{"SAUTI_OP_DSN", "SAUTI_OP_SESSION_DSN"} {
			dsn, err := env.Required(key)
			if err != nil {
				return err
			}
			if err := pg.RequireVerifiedTLS(dsn); err != nil {
				return fmt.Errorf("console-api: %s: %w", key, err)
			}
		}
		if roDSN := env.Default("SAUTI_OP_READONLY_DSN", ""); roDSN != "" {
			if err := pg.RequireVerifiedTLS(roDSN); err != nil {
				return fmt.Errorf("console-api: SAUTI_OP_READONLY_DSN: %w", err)
			}
		}
	}

	iss := env.Default("SAUTI_OIDC_ISSUER", "")
	var issURL *url.URL
	if iss != "" {
		if issURL, err = egress.BaseURL(iss); err != nil {
			return fmt.Errorf("console-api: SAUTI_OIDC_ISSUER %q: %w", iss, err)
		}
	}

	dsn, err := env.Required("SAUTI_OP_DSN")
	if err != nil {
		return err
	}
	opPool, err := pg.Connect(ctx, dsn, "console-api", 10)
	if err != nil {
		return err
	}
	defer lifecycle.Close(opPool.Close)
	store := opstore.New(opPool)

	reg := metrics.NewRegistry()
	pg.ExportPool(reg, opPool)

	sessDSN, err := env.Required("SAUTI_OP_SESSION_DSN")
	if err != nil {
		return err
	}
	sessPool, err := pg.Connect(ctx, sessDSN, "console-api-session", 6)
	if err != nil {
		return err
	}
	defer lifecycle.Close(sessPool.Close)
	sessionStore := opstore.New(sessPool)

	var repStore consoleapi.ReportingStore
	var roPing func(context.Context) error
	if roDSN := env.Default("SAUTI_OP_READONLY_DSN", ""); roDSN != "" {
		roPool, err := pg.Connect(ctx, roDSN, "console-api-ro", 4)
		if err != nil {
			return err
		}
		defer lifecycle.Close(roPool.Close)
		repStore = opstore.New(roPool)
		roPing = func(c context.Context) error { return roPool.Ping(c) }
	}

	var keys crypto.KeyProvider
	if senv == "production" {
		bao, err := openbao.OpenProduction(ctx)
		if err != nil {
			return err
		}
		if _, err := bao.Current(ctx, crypto.ClassIdentifiers); err != nil {
			return fmt.Errorf("console-api: OpenBao identifiers key: %w", err)
		}
		keys = bao
	} else {
		dev, err := devkeys.Open(env.Default("SAUTI_DEVKEYS_DIR", ".devkeys"), senv)
		if err != nil {
			return err
		}
		keys = dev
	}
	envCrypto := crypto.NewEnvelope(keys, rand.Reader)

	var gaz location.File
	gazPath := filepath.Join(cfgDir, "gated", "gazetteer.yaml")
	if b, err := os.ReadFile(gazPath); err == nil {
		parsed, perr := location.ParseFile(b)
		if perr != nil {
			return fmt.Errorf("console-api: parse %s: %w", gazPath, perr)
		}
		gaz = parsed
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Warn("gazetteer file unreadable", "path", gazPath, "err", err)
	}
	var rates financing.CostRates
	hasRates := false
	ratesPath := filepath.Join(cfgDir, "cost_rates.yaml")
	if b, err := os.ReadFile(ratesPath); err == nil {
		parsed, perr := financing.ParseCostRates(b)
		if perr != nil {
			return fmt.Errorf("console-api: parse %s: %w", ratesPath, perr)
		}
		rates = parsed
		hasRates = true
	} else if !errors.Is(err, os.ErrNotExist) {
		log.Warn("cost rates file unreadable", "path", ratesPath, "err", err)
	}

	var verifier *oidc.Verifier
	if issURL != nil {
		clientID, err := env.Required("SAUTI_OIDC_CLIENT_ID")
		if err != nil {
			return err
		}
		redirectURI, err := env.Required("SAUTI_OIDC_REDIRECT_URI")
		if err != nil {
			return err
		}
		allowHosts := append([]string{issURL.Hostname()}, env.List("SAUTI_OIDC_ALLOWED_HOSTS")...)
		verifier, err = oidc.NewVerifier(oidc.Config{
			Issuer:                iss,
			ClientID:              clientID,
			ClientSecret:          env.Default("SAUTI_OIDC_CLIENT_SECRET", ""),
			RedirectURI:           redirectURI,
			PostLogoutRedirectURI: env.Default("SAUTI_OIDC_POST_LOGOUT_URI", ""),
			RequireMFA:            strings.EqualFold(env.Default("SAUTI_OIDC_REQUIRE_MFA", ""), "true") || senv == "production",
			AllowedACRs:           env.List("SAUTI_OIDC_ALLOWED_ACRS"),
			HTTPClient:            egress.NewClient(allowHosts, 10*time.Second),
			AllowInsecureHTTP:     senv != "production",
			RequireAuthzIss:       senv == "production",
			RequirePKCES256:       senv == "production",
		})
		if err != nil {
			return err
		}
		if senv == "production" {
			if _, err := verifier.Discover(ctx); err != nil {
				return fmt.Errorf("console-api: production OIDC discovery failed: %w", err)
			}
		}
	}

	var devAuth *oidc.DevAuthenticator
	if devAuthFlag {
		devAuth, err = oidc.NewDevAuthenticator(senv)
		if err != nil {
			return err
		}
	}
	if senv == "production" && verifier == nil {
		return errors.New("console-api: production requires SAUTI_OIDC_ISSUER")
	}
	if verifier == nil && devAuth == nil {
		return errors.New("console-api: configure SAUTI_OIDC_ISSUER or SAUTI_CONSOLE_DEV_AUTH=true (dev/test only)")
	}

	trustedProxies := env.List("SAUTI_TRUSTED_PROXY_CIDRS")
	idleTimeout := 30 * time.Minute
	if raw := strings.TrimSpace(env.Default("SAUTI_SESSION_IDLE_TIMEOUT", "")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d <= 0 {
			return fmt.Errorf("console-api: invalid SAUTI_SESSION_IDLE_TIMEOUT %q", raw)
		}
		idleTimeout = d
	}
	var stepUpMaxAge time.Duration
	if raw := strings.TrimSpace(env.Default("SAUTI_STEP_UP_MAX_AGE", "")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil || d < 0 {
			return fmt.Errorf("console-api: invalid SAUTI_STEP_UP_MAX_AGE %q", raw)
		}
		stepUpMaxAge = d
	} else if verifier != nil {
		stepUpMaxAge = 15 * time.Minute
	}

	webDir := env.Default("SAUTI_CONSOLE_WEB_DIR", "")
	var dpop *oidc.DPoPVerifier
	if strings.EqualFold(env.Default("SAUTI_DPOP_ENABLED", "false"), "true") {
		if strings.TrimSpace(webDir) != "" {
			return errors.New("console-api: SAUTI_DPOP_ENABLED=true is not supported with the bundled browser console yet (use proof-capable non-browser clients only)")
		}
		dpop = oidc.NewDPoPVerifier(60 * time.Second)
		dpop.TrustForwardedProto = len(trustedProxies) > 0
	}

	var ems consoleapi.EMSSource
	if address := env.Default("SAUTI_EMS_ANSWERS_URL", ""); address != "" {
		if ems, err = emshttp.NewAnswersReader(address); err != nil {
			return fmt.Errorf("console-api: SAUTI_EMS_ANSWERS_URL: %w", err)
		}
	}

	ready := map[string]health.Check{
		"op_db":         func(c context.Context) error { return opPool.Ping(c) },
		"op_session_db": func(c context.Context) error { return sessPool.Ping(c) },
	}
	if roPing != nil {
		ready["op_ro_db"] = roPing
	}
	// The console's own database role cannot open a case. Only with the flag on
	// does it hold the role that can.
	var cases consoleapi.CaseDesk
	if cfg.Flags.EMSPhonedCases {
		intakeDSN, err := env.Required("SAUTI_OP_INTAKE_DSN")
		if err != nil {
			return err
		}
		pool, err := pg.Connect(ctx, intakeDSN, "console-api-intake", 4)
		if err != nil {
			return err
		}
		defer lifecycle.Close(pool.Close)
		if cases, err = caseDesk(ctx, cfg, opstore.New(pool), keys, senv == "production"); err != nil {
			return err
		}
		ready["op_intake_db"] = pool.Ping
	}
	handler, err := consoleapi.NewHandler(consoleapi.ServerConfig{
		Store:                     store,
		SessionStore:              sessionStore,
		ReportingStore:            repStore,
		PhoneOpener:               envCrypto,
		OIDC:                      verifier,
		DPoP:                      dpop,
		DevAuth:                   devAuth,
		Metrics:                   reg,
		Logger:                    log,
		SecureCookies:             senv == "production",
		AllowedOrigins:            env.List("SAUTI_CONSOLE_ALLOWED_ORIGINS"),
		TrustedProxyCIDRs:         trustedProxies,
		TileOrigin:                env.Default("SAUTI_CONSOLE_TILE_ORIGIN", ""),
		WebDir:                    webDir,
		Gazetteer:                 gaz,
		CostRates:                 rates,
		HasCostRates:              hasRates,
		SessionIdleTimeout:        idleTimeout,
		StepUpMaxAge:              stepUpMaxAge,
		EMS:                       ems,
		DeskCallsOn:               cfg.Flags.EMSDeskNotify,
		Cases:                     cases,
		Environment:               senv,
		StartGates:                cfg.StartGates(),
		CapabilityAwareForwarding: cfg.Flags.CapabilityAwareForwarding,
	})
	if err != nil {
		return err
	}

	adminMux := http.NewServeMux()
	adminMux.Handle("/", health.Handler(map[string]health.Check{"self": func(context.Context) error { return nil }}, ready))
	adminMux.Handle("GET /metrics", reg.Handler())

	httpAddr := env.Default("SAUTI_HTTP_ADDR", "127.0.0.1:8081")
	adminAddr := env.Default("SAUTI_ADMIN_ADDR", "127.0.0.1:9104")
	apiSrv := newAPIServer(httpAddr, handler, reg)
	adminSrv := health.AdminServer(adminAddr, adminMux)

	errCh := make(chan error, 2)
	go func() {
		log.Info("console-api listening", "addr", httpAddr, "env", senv, "dev_auth", devAuth != nil)
		if err := apiSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("console-api http: %w", err)
		}
	}()
	go func() {
		log.Info("console-api admin listening", "addr", adminAddr)
		if err := adminSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("console-api admin: %w", err)
		}
	}()

	// A failed listener ends the other one in order too, so a coordinator's
	// request in progress is answered.
	err = lifecycle.Await(ctx, stop, errCh)
	shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = apiSrv.Shutdown(shutCtx)
	_ = adminSrv.Shutdown(shutCtx)
	return err
}

// newAPIServer serves the console. Its Shutdown takes no new connection and then
// ends every open board, so that the browsers connect to another server at once.
func newAPIServer(addr string, h *consoleapi.Handler, reg *metrics.Registry) *http.Server {
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)
	srv := &http.Server{
		Addr:              addr,
		Handler:           obshttp.Wrap(h, obshttp.Options{Registry: reg, Service: "console-api"}),
		Protocols:         protocols,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	srv.RegisterOnShutdown(h.Close)
	return srv
}

// caseDesk builds intake as intake-gw does, with the same rules, places and
// checks, so a case that 912 phones in is decided on like a caller's.
func caseDesk(ctx context.Context, cfg config.Bundle, store *opstore.Store, keys crypto.KeyProvider, production bool) (consoleapi.CaseDesk, error) {
	root := env.Default("SAUTI_RULES_ROOT", ".")
	doc, sig, err := wiring.ReadTriageBundle(root, cfg.Triage.RulesFile)
	if err != nil {
		return nil, err
	}
	exp, err := wiring.ReadExpectations(root)
	if err != nil {
		return nil, err
	}
	built, err := wiring.BuildIntake(ctx, wiring.IntakeOptions{Config: cfg, Store: store, Keys: keys, Rand: rand.Reader,
		TriageDoc: doc, TriageSig: sig, Expectations: exp, Production: production})
	if err != nil {
		return nil, fmt.Errorf("console-api: ems_phoned_cases: %w", err)
	}
	return built.Service, nil
}
