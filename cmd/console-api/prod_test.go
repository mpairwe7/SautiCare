package main

import (
	"strings"
	"testing"
)

func setValidProductionOIDC(t *testing.T) {
	t.Helper()
	t.Setenv("SAUTI_OIDC_ISSUER", "https://idp.example/realms/sauti")
	t.Setenv("SAUTI_OIDC_CLIENT_ID", "console")
	t.Setenv("SAUTI_OIDC_CLIENT_SECRET", "not-a-real-secret")
	t.Setenv("SAUTI_OIDC_REDIRECT_URI", "https://console.example/auth/callback")
	t.Setenv("SAUTI_OIDC_REQUIRE_MFA", "")
	t.Setenv("SAUTI_OIDC_POST_LOGOUT_URI", "")
}

func TestCheckProductionOIDC(t *testing.T) {
	t.Setenv("SAUTI_OIDC_ISSUER", "")
	t.Setenv("SAUTI_OIDC_CLIENT_ID", "")
	t.Setenv("SAUTI_OIDC_REDIRECT_URI", "")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "SAUTI_OIDC_ISSUER") {
		t.Fatalf("missing issuer: %v", err)
	}
	setValidProductionOIDC(t)
	t.Setenv("SAUTI_OIDC_ISSUER", "http://idp.example/realms/sauti")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("http issuer: %v", err)
	}
	setValidProductionOIDC(t)
	if err := checkProductionOIDC(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAUTI_OIDC_ISSUER", "https://localhost/realms/sauti")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("localhost issuer: %v", err)
	}
	t.Setenv("SAUTI_OIDC_ISSUER", "https://127.0.0.1/realms/sauti")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("loopback issuer: %v", err)
	}
	t.Setenv("SAUTI_OIDC_ISSUER", "https://127.0.0.2/realms/sauti")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("loopback alias issuer: %v", err)
	}
	t.Setenv("SAUTI_OIDC_ISSUER", "https://localhost./realms/sauti")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("trailing-dot localhost issuer: %v", err)
	}
	t.Setenv("SAUTI_OIDC_ISSUER", "https://[::ffff:127.0.0.1]/realms/sauti")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("mapped loopback issuer: %v", err)
	}
	setValidProductionOIDC(t)
	t.Setenv("SAUTI_OIDC_REQUIRE_MFA", "false")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "MFA") {
		t.Fatalf("MFA disabled: %v", err)
	}
	setValidProductionOIDC(t)
	t.Setenv("SAUTI_OIDC_CLIENT_SECRET", "")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "CLIENT_SECRET") {
		t.Fatalf("missing client secret: %v", err)
	}
	setValidProductionOIDC(t)
	t.Setenv("SAUTI_OIDC_REDIRECT_URI", "https://127.0.0.1:7861/auth/callback")
	if err := checkProductionOIDC(); err == nil || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("loopback redirect: %v", err)
	}
}

func TestCheckProductionOpenBao(t *testing.T) {
	t.Setenv("SAUTI_OPENBAO_ADDR", "")
	t.Setenv("SAUTI_OPENBAO_TOKEN", "")
	t.Setenv("SAUTI_OPENBAO_ROLE_ID", "")
	t.Setenv("SAUTI_OPENBAO_SECRET_ID", "")
	if err := checkProductionOpenBao(); err == nil || !strings.Contains(err.Error(), "SAUTI_OPENBAO_ADDR") {
		t.Fatalf("missing OpenBao: %v", err)
	}
	t.Setenv("SAUTI_OPENBAO_ADDR", "http://openbao.sauti.ug:8200")
	t.Setenv("SAUTI_OPENBAO_TOKEN", "s.lab-not-a-real-token")
	if err := checkProductionOpenBao(); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("http OpenBao: %v", err)
	}
	t.Setenv("SAUTI_OPENBAO_ADDR", "https://127.0.0.1:8200")
	if err := checkProductionOpenBao(); err == nil || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("loopback OpenBao: %v", err)
	}
	t.Setenv("SAUTI_OPENBAO_ADDR", "https://127.0.0.2:8200")
	if err := checkProductionOpenBao(); err == nil || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("loopback alias OpenBao: %v", err)
	}
	t.Setenv("SAUTI_OPENBAO_ADDR", "https://bao.local.:8200")
	if err := checkProductionOpenBao(); err == nil || !strings.Contains(err.Error(), "lab host") {
		t.Fatalf("trailing-dot lab OpenBao: %v", err)
	}
}
