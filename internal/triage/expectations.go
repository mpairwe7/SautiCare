package triage

import (
	"fmt"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Expectations are the expected severity of every declared input
// combination. Placeholder rows are derived from the committed rule and
// marked PENDING-MD-PI. They are not clinical authorship (P-2). Production
// refuses status pending.
type Expectations struct {
	Status     string           `yaml:"status"`
	AuthoredBy string           `yaml:"authored_by"`
	Rows       []ExpectationRow `yaml:"rows"`
}

// ExpectationRow is one input combination and its expected severity.
type ExpectationRow struct {
	Inputs   Inputs `yaml:"inputs"`
	Severity string `yaml:"severity"`
}

// LoadExpectations parses expected.yaml. It does not treat the file as a
// signed clinical oracle until status is approved.
func LoadExpectations(data []byte) (Expectations, error) {
	var e Expectations
	if err := yaml.Unmarshal(data, &e); err != nil {
		return Expectations{}, fmt.Errorf("triage: expectations: %w", err)
	}
	if e.Status != "pending" && e.Status != "approved" {
		return Expectations{}, fmt.Errorf("triage: expectations status %q", e.Status)
	}
	if strings.TrimSpace(e.AuthoredBy) == "" {
		return Expectations{}, fmt.Errorf("triage: expectations authored_by is required")
	}
	return e, nil
}

// Match reports combinations missing from the expectations or disagreeing
// with the engine. Completeness is a software gate; pending authorship still
// blocks production.
func (e Expectations) Match(engine *Engine) error {
	want := map[Inputs]string{}
	for _, row := range e.Rows {
		want[row.Inputs] = row.Severity
	}
	var problems []string
	for _, in := range engine.Domain() {
		got, ok := want[in]
		if !ok {
			problems = append(problems, fmt.Sprintf("missing expectation for %+v", in))
			continue
		}
		if sev := engine.Classify(in); sev.RuleError || sev.Severity != got {
			problems = append(problems, fmt.Sprintf("%+v: expectation %s, bundle %s", in, got, sev.Severity))
		}
		delete(want, in)
	}
	for in := range want {
		problems = append(problems, fmt.Sprintf("expectation outside the domain: %+v", in))
	}
	if len(problems) > 0 {
		return fmt.Errorf("triage: expectations: %s", strings.Join(problems, "; "))
	}
	return nil
}

// ProductionReady refuses pending or engineer-authored placeholder
// expectations. Clinicians must sign their own table (P-2).
func (e Expectations) ProductionReady() error {
	switch {
	case e.Status != "approved":
		return fmt.Errorf("%w: expectations status %s", ErrNotProductionReady, e.Status)
	case strings.Contains(e.AuthoredBy, "PENDING-MD-PI"):
		return fmt.Errorf("%w: expectations authored_by %s", ErrNotProductionReady, e.AuthoredBy)
	}
	return nil
}

// DerivePlaceholder builds pending expectations from the committed rule.
// The rows are mechanical, not independently authored clinical evidence.
func DerivePlaceholder(engine *Engine) Expectations {
	e := Expectations{Status: "pending", AuthoredBy: "PENDING-MD-PI"}
	for _, in := range engine.Domain() {
		e.Rows = append(e.Rows, ExpectationRow{Inputs: in, Severity: engine.Classify(in).Severity})
	}
	return e
}
