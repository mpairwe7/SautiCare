package dsr

import (
	"fmt"
	"regexp"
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

// SubjectNoticeDirective records Uganda PDPO §23(2) direction on subject notice.
type SubjectNoticeDirective string

const (
	DirectiveUnset       SubjectNoticeDirective = ""
	DirectivePendingPDPO SubjectNoticeDirective = "pending_pdpo"
	DirectiveNotify      SubjectNoticeDirective = "directed_notify"
	DirectiveNoNotify    SubjectNoticeDirective = "directed_no_notify"
)

var form7Pattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/-]{0,63}$`)
var validDirectives = []SubjectNoticeDirective{DirectiveUnset, DirectivePendingPDPO, DirectiveNotify, DirectiveNoNotify}

// Valid reports whether d is an accepted PDPO subject-notice directive.
func (d SubjectNoticeDirective) Valid() bool { return slices.Contains(validDirectives, d) }

// ValidateBreachMetadata validates optional PDPO Form 7 reference and directive.
func ValidateBreachMetadata(form7Ref string, directive SubjectNoticeDirective) error {
	if form7Ref != "" && !form7Pattern.MatchString(form7Ref) {
		return fmt.Errorf("dsr: invalid pdpo_form7_ref %q", form7Ref)
	}
	if !directive.Valid() {
		return fmt.Errorf("dsr: invalid subject_notice_directive %q", directive)
	}
	return nil
}

// BreachTimers holds the DPPA s.23 immediate clock and the R12 24h, 48h, 72h
// and 7-day deadlines. DueImmediate equals detectedAt: notification is due
// when the breach is recorded. PDPO registration itself is out of scope.
type BreachTimers struct {
	DueImmediate time.Time
	Due24h       time.Time
	Due48h       time.Time
	Due72h       time.Time
	Due7d        time.Time
}

var validSeverities = []BreachSeverity{SeverityLow, SeverityMedium, SeverityHigh, SeverityCritical}
var validBreachStatuses = []BreachStatus{
	BreachOpen, BreachContained, BreachNotifiedAuthority, BreachNotifiedSubjects, BreachClosed,
}

// Valid reports whether s is a known breach severity.
func (s BreachSeverity) Valid() bool { return slices.Contains(validSeverities, s) }

// Valid reports whether s is a known breach status.
func (s BreachStatus) Valid() bool { return slices.Contains(validBreachStatuses, s) }

// ComputeBreachTimers returns the immediate DPPA s.23 clock and the R12 24h/48h/72h/7d deadlines from detectedAt.
func ComputeBreachTimers(detectedAt time.Time) BreachTimers {
	t := detectedAt.UTC()
	return BreachTimers{
		DueImmediate: t,
		Due24h:       t.Add(24 * time.Hour),
		Due48h:       t.Add(48 * time.Hour),
		Due72h:       t.Add(72 * time.Hour),
		Due7d:        t.Add(7 * 24 * time.Hour),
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

// ValidateBreachTransition enforces Uganda DPPA 2019 §23 Form 7 and subject-notice
// directive requirements alongside forward-only stage progression.
func ValidateBreachTransition(from, to BreachStatus, effectiveForm7 string, effectiveDirective SubjectNoticeDirective) error {
	if !CanAdvanceBreach(from, to) {
		return fmt.Errorf("dsr: illegal breach transition %q -> %q", from, to)
	}
	if err := ValidateBreachMetadata(effectiveForm7, effectiveDirective); err != nil {
		return err
	}
	order := map[BreachStatus]int{
		BreachOpen: 0, BreachContained: 1, BreachNotifiedAuthority: 2, BreachNotifiedSubjects: 3, BreachClosed: 4,
	}
	if order[to] >= order[BreachNotifiedAuthority] && effectiveForm7 == "" {
		return fmt.Errorf("dsr: pdpo_form7_ref is required before notifying authority or closing")
	}
	if order[to] >= order[BreachNotifiedSubjects] && order[from] < order[BreachNotifiedAuthority] {
		return fmt.Errorf("dsr: authority must be notified before notifying subjects or closing")
	}
	if to == BreachClosed && from == BreachNotifiedAuthority && effectiveDirective != DirectiveNoNotify {
		return fmt.Errorf("dsr: direct closure without subject notice requires directed_no_notify directive")
	}
	if order[from] >= order[BreachNotifiedSubjects] && effectiveDirective == DirectiveNoNotify {
		return fmt.Errorf("dsr: cannot set directed_no_notify after subjects were already notified")
	}
	return nil
}
