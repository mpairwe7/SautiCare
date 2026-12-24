package main

import (
	"strings"
	"testing"
)

func TestRunRefusesProduction(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	err := run()
	if err == nil || !strings.Contains(err.Error(), "refusing to start") {
		t.Fatalf("production retention-agent = %v", err)
	}
}
