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
