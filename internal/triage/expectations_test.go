package triage

import (
	"errors"
	"os"
	"testing"

	"go.yaml.in/yaml/v4"
)

func TestPlaceholderExpectationsCoverTheDomainAndStayPending(t *testing.T) {
	e := load(t, rules)
	got := DerivePlaceholder(e)
	if err := got.Match(e); err != nil {
		t.Fatal(err)
	}
	if err := got.ProductionReady(); !errors.Is(err, ErrNotProductionReady) {
		t.Fatalf("placeholder expectations ready for production: %v", err)
	}
}

func TestRepositoryExpectationsCoverTheCommittedRule(t *testing.T) {
	doc, err := os.ReadFile("../../triage-rules/tool1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile("../../triage-rules/tool1.yaml.sig")
	if err != nil {
		t.Fatal(err)
	}
	trustDoc, err := os.ReadFile("../../config/gated/triage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var trust struct {
		TrustedKeys map[string]string `yaml:"trusted_keys"`
	}
	if err := yaml.Unmarshal(trustDoc, &trust); err != nil {
		t.Fatal(err)
	}
	keys, err := DecodeTrustedKeys(trust.TrustedKeys)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := Load(doc, sig, keys)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../../triage-rules/expected.yaml")
	if err != nil {
		t.Fatal(err)
	}
	exp, err := LoadExpectations(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := exp.Match(engine); err != nil {
		t.Fatal(err)
	}
	if exp.Status != "pending" || exp.AuthoredBy != "PENDING-MD-PI" {
		t.Fatalf("repository expectations status=%s authored_by=%s, want pending PENDING-MD-PI", exp.Status, exp.AuthoredBy)
	}
	if err := exp.ProductionReady(); !errors.Is(err, ErrNotProductionReady) {
		t.Fatalf("pending clinical expectations accepted for production: %v", err)
	}
}

func TestWritePlaceholderExpectations(t *testing.T) {
	if os.Getenv("SAUTI_WRITE_EXPECTATIONS") != "1" {
		t.Skip("set SAUTI_WRITE_EXPECTATIONS=1 to regenerate the pending placeholder table")
	}
	doc, err := os.ReadFile("../../triage-rules/tool1.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile("../../triage-rules/tool1.yaml.sig")
	if err != nil {
		t.Fatal(err)
	}
	trustDoc, err := os.ReadFile("../../config/gated/triage.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var trust struct {
		TrustedKeys map[string]string `yaml:"trusted_keys"`
	}
	if err := yaml.Unmarshal(trustDoc, &trust); err != nil {
		t.Fatal(err)
	}
	keys, err := DecodeTrustedKeys(trust.TrustedKeys)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := Load(doc, sig, keys)
	if err != nil {
		t.Fatal(err)
	}
	exp := DerivePlaceholder(engine)
	out, err := yaml.Marshal(exp)
	if err != nil {
		t.Fatal(err)
	}
	header := []byte("# Mechanical placeholder derived from the committed rule (P-2).\n# Not independently authored clinical evidence. status pending blocks production.\n# Clinicians must replace this table with their own signed expectations.\n")
	if err := os.WriteFile("../../triage-rules/expected.yaml", append(header, out...), 0o644); err != nil {
		t.Fatal(err)
	}
}
