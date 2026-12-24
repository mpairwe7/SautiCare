package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestRunRefusesDevAuthInProduction(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	t.Setenv("SAUTI_CONFIG_DIR", "../../config")
	t.Setenv("SAUTI_CONSOLE_DEV_AUTH", "true")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	err := run(log)
	if err == nil || !strings.Contains(err.Error(), "SAUTI_CONSOLE_DEV_AUTH") {
		t.Fatalf("expected production dev-auth refusal, got %v", err)
	}
}

func TestRunRefusesProductionWhileProtocolPending(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	t.Setenv("SAUTI_CONFIG_DIR", "../../config")
	t.Setenv("SAUTI_CONSOLE_DEV_AUTH", "false")
	t.Setenv("SAUTI_OIDC_ISSUER", "https://idp.example.ug/realms/sauti")
	t.Setenv("SAUTI_OIDC_CLIENT_ID", "sauti-console")
	t.Setenv("SAUTI_OIDC_CLIENT_SECRET", "not-a-real-secret")
	t.Setenv("SAUTI_OIDC_REDIRECT_URI", "https://console.example.ug/auth/callback")
	t.Setenv("SAUTI_OPENBAO_ADDR", "https://openbao.sauti.ug:8200")
	t.Setenv("SAUTI_OPENBAO_TOKEN", "s.lab-not-a-real-token")
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	err := run(log)
	if err == nil || !strings.Contains(err.Error(), "protocol_status") {
		t.Fatalf("expected pending protocol refusal, got %v", err)
	}
}
