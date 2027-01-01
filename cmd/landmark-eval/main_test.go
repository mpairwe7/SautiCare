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

func TestLandmarkEvalRefusesUnsetEnvironment(t *testing.T) {
	t.Setenv("SAUTI_ENV", "")
	if err := run(); err == nil || !strings.Contains(err.Error(), "SAUTI_ENV") {
		t.Fatalf("unset SAUTI_ENV landmark-eval = %v", err)
	}
}

func TestLandmarkEvalScoresSyntheticCases(t *testing.T) {
	t.Setenv("SAUTI_ENV", "test")
	t.Chdir("../..")
	if err := run(); err != nil {
		t.Fatal(err)
	}
}

func TestReadCasesFileRejectsTraversal(t *testing.T) {
	t.Chdir("../..")
	if _, err := readCasesFile("../landmarks.yaml"); err == nil {
		t.Fatal("expected traversal path to be refused")
	}
	if _, err := readCasesFile("/etc/passwd"); err == nil {
		t.Fatal("expected absolute path to be refused")
	}
	if _, err := readCasesFile("tests/eval/landmarks.yaml"); err != nil {
		t.Fatal(err)
	}
}
