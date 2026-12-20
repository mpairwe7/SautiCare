// Package consent models the closed study consent vocabulary and state
// transitions that order Tool 4 follow-up interviews and gate analytic exports
// (spec §4.3; Hard Constraint 10; db/analytic/migrations/0001_meds.sql).
package consent

import (
	"errors"
	"fmt"
	"slices"
)

// Status names a record's consent state. The exported states match
// analytic.meds_records.consent_status exactly.
type Status string

const (
	StatusPending            Status = "pending"
	StatusConsented          Status = "consented"
	StatusGuardianPermission Status = "guardian_permission"
	StatusAssent             Status = "assent"
	StatusDeclined           Status = "declined"
	StatusWithdrawn          Status = "withdrawn"
	StatusLateContact        Status = "late_contact"
	StatusWaiver             Status = "waiver"
)

// WaiverReason names the ethics-approved reason required when Status is waiver.
type WaiverReason string

const (
	WaiverDeceased           WaiverReason = "deceased"
	WaiverUntraceable        WaiverReason = "untraceable"
	WaiverUnableToUnderstand WaiverReason = "unable_to_understand"
)

var validStatuses = []Status{
	StatusPending, StatusConsented, StatusGuardianPermission, StatusAssent,
	StatusDeclined, StatusWithdrawn, StatusLateContact, StatusWaiver,
}

var validWaiverReasons = []WaiverReason{
	WaiverDeceased, WaiverUntraceable, WaiverUnableToUnderstand,
}

// Valid reports whether s is a recognised consent status.
func (s Status) Valid() bool { return slices.Contains(validStatuses, s) }

// Valid reports whether r is an ethics-approved waiver reason.
func (r WaiverReason) Valid() bool { return slices.Contains(validWaiverReasons, r) }

// ExportPermitted reports whether a record carrying s may enter the analytic
// store (Hard Constraint 10; db/analytic/migrations/0001_meds.sql).
func (s Status) ExportPermitted() bool {
	switch s {
	case StatusConsented, StatusGuardianPermission, StatusAssent, StatusWaiver:
		return true
	default:
		return false
	}
}

// InterviewAllowed reports whether Tool 4 follow-up questions may proceed
// under s (consent-first ordering; roadmap phase 6).
func (s Status) InterviewAllowed() bool {
	switch s {
	case StatusConsented, StatusGuardianPermission, StatusAssent:
		return true
	default:
		return false
	}
}

// ValidatePair checks that waiver_reason is set if and only if status is waiver.
func ValidatePair(s Status, r WaiverReason) error {
	if !s.Valid() {
		return fmt.Errorf("consent: unknown status %q", s)
	}
	if s == StatusWaiver {
		if !r.Valid() {
			return fmt.Errorf("consent: waiver requires an allowed reason, got %q", r)
		}
		return nil
	}
	if r != "" {
		return fmt.Errorf("consent: status %q must not carry waiver reason %q", s, r)
	}
	return nil
}

// ErrInvalidTransition is returned when a consent change violates lifecycle rules.
var ErrInvalidTransition = errors.New("consent: invalid transition")

// CanTransition enforces that withdrawn is terminal (an exported record
// suppressed by withdrawal can never be re-consented silently).
func CanTransition(from, to Status) bool {
	if !from.Valid() || !to.Valid() {
		return false
	}
	if from == to {
		return true
	}
	if from == StatusWithdrawn {
		return false
	}
	return true
}

// CheckTransition validates both the target pair and the lifecycle edge.
func CheckTransition(from, to Status, reason WaiverReason) error {
	if err := ValidatePair(to, reason); err != nil {
		return err
	}
	if !CanTransition(from, to) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, from, to)
	}
	return nil
}
