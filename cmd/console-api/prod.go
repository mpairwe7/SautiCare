package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// checkProductionOIDC requires a real IdP before production may proceed.
// OpenBao is still required afterwards; this check exists so a later key
// provider cannot start the console without an issuer (ADR-0056).
func checkProductionOIDC() error {
	iss := strings.TrimSpace(os.Getenv("SAUTI_OIDC_ISSUER"))
	if iss == "" {
		return errors.New("console-api: production requires SAUTI_OIDC_ISSUER")
	}
	u, err := url.Parse(iss)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return fmt.Errorf("console-api: production SAUTI_OIDC_ISSUER must be https, got %q", iss)
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" || strings.HasSuffix(host, ".local") {
		return fmt.Errorf("console-api: production SAUTI_OIDC_ISSUER must be a real IdP, got lab host %q", host)
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("SAUTI_OIDC_REQUIRE_MFA")), "false") {
		return errors.New("console-api: production requires MFA; SAUTI_OIDC_REQUIRE_MFA=false is refused")
	}
	if strings.TrimSpace(os.Getenv("SAUTI_OIDC_CLIENT_ID")) == "" {
		return errors.New("console-api: production requires SAUTI_OIDC_CLIENT_ID")
	}
	redirect := strings.TrimSpace(os.Getenv("SAUTI_OIDC_REDIRECT_URI"))
	if redirect == "" || !strings.HasSuffix(redirect, "/auth/callback") {
		return errors.New("console-api: production SAUTI_OIDC_REDIRECT_URI must end in /auth/callback")
	}
	ru, err := url.Parse(redirect)
	if err != nil || ru.Scheme != "https" {
		return errors.New("console-api: production SAUTI_OIDC_REDIRECT_URI must be https")
	}
	return nil
}
