package main

import (
	"strings"
	"testing"
)

func TestRunRefusesProduction(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	err := run()
	if err == nil || !strings.Contains(err.Error(), "refusing to start") {
		t.Fatalf("production payments = %v", err)
	}
}

func TestRunLabSimulator(t *testing.T) {
	t.Setenv("SAUTI_ENV", "test")
	if err := run(); err != nil {
		t.Fatal(err)
	}
}

func TestRunRefusesCollectionRuntime(t *testing.T) {
	t.Setenv("SAUTI_ENV", "test")
	t.Setenv("SAUTI_PAYMENT_RAILS", "testdata/collection_on.yaml")
	err := run()
	if err == nil || !strings.Contains(err.Error(), "collection runtime") {
		t.Fatalf("collection runtime = %v", err)
	}
}
