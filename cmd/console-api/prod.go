package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"sautihealth.com/sauti/internal/platform/openbao"
)

// checkProductionOIDC requires a real IdP before production may proceed.
// OpenBao is still required afterwards; this check exists so a later key
// provider cannot start the console without an issuer (ADR-0056, ADR-0060).
func checkProductionOIDC() error {
	iss := strings.TrimSpace(os.Getenv("SAUTI_OIDC_ISSUER"))
	if iss == "" {
		return errors.New("console-api: production requires SAUTI_OIDC_ISSUER")
	}
	u, err := url.Parse(iss)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("console-api: production SAUTI_OIDC_ISSUER must be https, got %q", iss)
	}
	host := strings.ToLower(u.Hostname())
	if isLabAuthHost(host) {
		return fmt.Errorf("console-api: production SAUTI_OIDC_ISSUER must be a real IdP, got lab host %q", host)
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("SAUTI_OIDC_REQUIRE_MFA")), "false") {
		return errors.New("console-api: production requires MFA; SAUTI_OIDC_REQUIRE_MFA=false is refused")
	}
	if strings.TrimSpace(os.Getenv("SAUTI_OIDC_CLIENT_ID")) == "" {
		return errors.New("console-api: production requires SAUTI_OIDC_CLIENT_ID")
	}
	if strings.TrimSpace(os.Getenv("SAUTI_OIDC_CLIENT_SECRET")) == "" {
		return errors.New("console-api: production requires SAUTI_OIDC_CLIENT_SECRET for the confidential BFF client")
	}
	redirect := strings.TrimSpace(os.Getenv("SAUTI_OIDC_REDIRECT_URI"))
	ru, err := url.Parse(redirect)
	if err != nil || ru.Scheme != "https" || ru.Hostname() == "" || ru.User != nil || ru.RawQuery != "" || ru.Fragment != "" {
		return errors.New("console-api: production SAUTI_OIDC_REDIRECT_URI must be https")
	}
	if ru.Path != "/auth/callback" {
		return errors.New("console-api: production SAUTI_OIDC_REDIRECT_URI must be exactly /auth/callback")
	}
	if isLabAuthHost(strings.ToLower(ru.Hostname())) {
		return fmt.Errorf("console-api: production SAUTI_OIDC_REDIRECT_URI must be a real console host, got lab host %q", ru.Hostname())
	}
	if post := strings.TrimSpace(os.Getenv("SAUTI_OIDC_POST_LOGOUT_URI")); post != "" {
		pu, err := url.Parse(post)
		if err != nil || pu.Scheme != "https" || pu.Hostname() == "" || isLabAuthHost(strings.ToLower(pu.Hostname())) {
			return errors.New("console-api: production SAUTI_OIDC_POST_LOGOUT_URI must be https on a real host")
		}
	}
	return nil
}

func checkProductionOpenBao() error {
	_, err := openbao.ProductionConfigFromEnv()
	return err
}

func isLabAuthHost(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || strings.HasSuffix(host, ".local")
}
