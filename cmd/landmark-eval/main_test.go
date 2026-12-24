package main

import (
	"strings"
	"testing"
)

func TestLandmarkEvalRefusesProduction(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	if err := run(); err == nil || !strings.Contains(err.Error(), "production") {
		t.Fatalf("production landmark-eval = %v", err)
	}
}

func TestLandmarkEvalScoresSyntheticCases(t *testing.T) {
	t.Setenv("SAUTI_ENV", "test")
	t.Chdir("../..")
	if err := run(); err != nil {
		t.Fatal(err)
	}
}
