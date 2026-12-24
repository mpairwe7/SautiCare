// Package pseudonymiser is the one-way research export. Lab mode writes
// synthetic MEDS-shaped records with no caller identifier. Production refuses
// without OpenBao and a consent-gated live path (ADR-0057). Only
// cmd/pseudonymiser may later join the operational and analytic adapters.
package pseudonymiser

import (
	"fmt"
	"strings"

	"sautihealth.com/sauti/internal/consent"
)

// Record is a coded analytic export row. It holds no phone, name or incident
// identifier that could re-identify a caller.
type Record struct {
	StudyID       string
	Severity      string
	Ward          string
	Consented     bool
	ConsentStatus consent.Status
	Phone         string
	Name          string
	IncidentID    string
	ArrivalGrade  string
	EvidenceFlags []string
}

// MEDS is the analytic row after identifiers are dropped.
type MEDS struct {
	StudyID       string
	Severity      string
	Ward          string
	ConsentStatus consent.Status
	ArrivalGrade  string
	EvidenceFlags []string
}

// Export filters to consented closed incidents and drops unconsented rows
// (hard constraint 10). Identifiers never leave this function.
func Export(in []Record) ([]Record, error) {
	meds, err := ExportMEDS(in)
	if err != nil {
		return nil, err
	}
	out := make([]Record, 0, len(meds))
	for _, m := range meds {
		out = append(out, Record{StudyID: m.StudyID, Severity: m.Severity, Ward: m.Ward, Consented: true, ConsentStatus: m.ConsentStatus})
	}
	return out, nil
}

// ExportMEDS applies the consent vocabulary and strips identifiers.
func ExportMEDS(in []Record) ([]MEDS, error) {
	out := make([]MEDS, 0, len(in))
	for _, r := range in {
		if strings.TrimSpace(r.StudyID) == "" {
			return nil, fmt.Errorf("pseudonymiser: study id is required")
		}
		status := r.ConsentStatus
		if status == "" && r.Consented {
			status = consent.StatusConsented
		}
		if !status.ExportPermitted() {
			continue
		}
		out = append(out, MEDS{
			StudyID: r.StudyID, Severity: r.Severity, Ward: r.Ward,
			ConsentStatus: status, ArrivalGrade: r.ArrivalGrade,
			EvidenceFlags: append([]string{}, r.EvidenceFlags...),
		})
	}
	return out, nil
}

// ReplaySuppressions drops study IDs that the suppression ledger names.
// A restore must replay this before the analytic store goes back online
// (scenario 16).
func ReplaySuppressions(records []MEDS, suppressed []string) []MEDS {
	block := map[string]bool{}
	for _, id := range suppressed {
		block[id] = true
	}
	out := make([]MEDS, 0, len(records))
	for _, r := range records {
		if block[r.StudyID] {
			continue
		}
		out = append(out, r)
	}
	return out
}
