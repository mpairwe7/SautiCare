package main

import (
	"strings"
	"testing"
)

func TestEvalRefusesAutoLanguage(t *testing.T) {
	t.Setenv("SAUTI_ENV", "test")
	if err := runArgs([]string{"-dir", t.TempDir(), "-language", "auto"}); err == nil {
		t.Fatal("auto language accepted")
	}
}

func TestEvalRequiresDir(t *testing.T) {
	t.Setenv("SAUTI_ENV", "test")
	if err := runArgs([]string{"-language", "en"}); err == nil {
		t.Fatal("missing -dir accepted")
	}
}

func TestEvalRefusesUnsetEnvironment(t *testing.T) {
	t.Setenv("SAUTI_ENV", "")
	err := runArgs([]string{"-dir", t.TempDir(), "-language", "en"})
	if err == nil || !strings.Contains(err.Error(), "SAUTI_ENV") {
		t.Fatalf("unset SAUTI_ENV = %v", err)
	}
}

func TestEvalRefusesProduction(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	err := runArgs([]string{"-dir", t.TempDir(), "-language", "en"})
	if err == nil || !strings.Contains(err.Error(), "production") {
		t.Fatalf("production = %v", err)
	}
}

func TestEvalSessionRefusesProduction(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	err := runArgs([]string{"-dir", t.TempDir(), "-language", "en", "-session"})
	if err == nil || !strings.Contains(err.Error(), "production") {
		t.Fatalf("production session = %v", err)
	}
}
