package main

import (
	"strings"
	"testing"
)

func TestCheckProductionOIDC(t *testing.T) {
	t.Setenv("SAUTI_OIDC_ISSUER", "")
	t.Setenv("SAUTI_OIDC_CLIENT_ID", "")
	t.Setenv("SAUTI_OIDC_REDIRECT_URI", "")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "SAUTI_OIDC_ISSUER") {
		t.Fatalf("missing issuer: %v", err)
	}
	t.Setenv("SAUTI_OIDC_ISSUER", "http://idp.example/realms/sauti")
	t.Setenv("SAUTI_OIDC_CLIENT_ID", "console")
	t.Setenv("SAUTI_OIDC_REDIRECT_URI", "https://console.example/auth/callback")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("http issuer: %v", err)
	}
	t.Setenv("SAUTI_OIDC_ISSUER", "https://idp.example/realms/sauti")
	if err := checkProductionOIDC(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAUTI_OIDC_ISSUER", "https://localhost/realms/sauti")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("localhost issuer: %v", err)
	}
	t.Setenv("SAUTI_OIDC_ISSUER", "https://idp.example/realms/sauti")
	t.Setenv("SAUTI_OIDC_REQUIRE_MFA", "false")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "MFA") {
		t.Fatalf("MFA disabled: %v", err)
	}
}
