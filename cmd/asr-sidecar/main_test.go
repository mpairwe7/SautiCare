package main

import (
	"log/slog"
	"testing"
)

func TestSidecarRefusesProduction(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	err := run(slog.Default())
	if err == nil {
		t.Fatal("production start succeeded")
	}
}

func TestSidecarRefusesUnknownEngine(t *testing.T) {
	t.Setenv("SAUTI_ENV", "test")
	t.Setenv("SAUTI_ASR_ENGINE", "cloud")
	if err := run(slog.Default()); err == nil {
		t.Fatal("cloud engine accepted")
	}
}

func TestLookWhisperDoesNotPanic(t *testing.T) {
	_ = lookWhisper()
}
