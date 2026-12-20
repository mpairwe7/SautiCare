package dsr

import (
	"fmt"
	"slices"
	"time"
)

// BreachSeverity classifies a security or privacy incident (ISP §7, R12).
type BreachSeverity string

const (
	SeverityLow      BreachSeverity = "low"
	SeverityMedium   BreachSeverity = "medium"
	SeverityHigh     BreachSeverity = "high"
	SeverityCritical BreachSeverity = "critical"
)

// BreachStatus tracks a breach through statutory notification stages.
type BreachStatus string

const (
	BreachOpen              BreachStatus = "open"
	BreachContained         BreachStatus = "contained"
	BreachNotifiedAuthority BreachStatus = "notified_authority"
	BreachNotifiedSubjects  BreachStatus = "notified_subjects"
	BreachClosed            BreachStatus = "closed"
)

// BreachTimers holds the server-derived 24h, 48h, 72h and 7-day deadlines (R12).
type BreachTimers struct {
	Due24h time.Time
	Due48h time.Time
	Due72h time.Time
	Due7d  time.Time
}

var validSeverities = []BreachSeverity{SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical}
var validBreachStatuses = []BreachStatus{
	BreachOpen, BreachContained, BreachNotifiedAuthority, BreachNotifiedSubjects, BreachClosed,
}

// Valid reports whether s is a known breach severity.
func (s BreachSeverity) Valid() bool { return slices.Contains(validSeverities, s) }

// Valid reports whether s is a known breach status.
func (s BreachStatus) Valid() bool { return slices.Contains(validBreachStatuses, s) }

// ComputeBreachTimers returns the four statutory notification deadlines from detectedAt.
func ComputeBreachTimers(detectedAt time.Time) BreachTimers {
	t := detectedAt.UTC()
	return BreachTimers{
		Due24h: t.Add(24 * time.Hour),
		Due48h: t.Add(48 * time.Hour),
		Due72h: t.Add(72 * time.Hour),
		Due7d:  t.Add(7 * 24 * time.Hour),
	}
}

// ValidateBreachCreate checks coded inputs (no free-text patient PII).
func ValidateBreachCreate(summaryCode string, sev BreachSeverity) error {
	if !codePattern.MatchString(summaryCode) {
		return fmt.Errorf("dsr: invalid breach summary_code %q", summaryCode)
	}
	if !sev.Valid() {
		return fmt.Errorf("dsr: unknown breach severity %q", sev)
	}
	return nil
}

// CanAdvanceBreach enforces forward-only statutory breach progression.
func CanAdvanceBreach(from, to BreachStatus) bool {
	if !from.Valid() || !to.Valid() || from == BreachClosed {
		return false
	}
	order := map[BreachStatus]int{
		BreachOpen: 0, BreachContained: 1, BreachNotifiedAuthority: 2, BreachNotifiedSubjects: 3, BreachClosed: 4,
	}
	return order[to] > order[from]
}
