// Package field is the M3 field-and-verification context: next status,
// arrival plausibility, and pending Tool 2 codes. It never invents clinical
// wording. Production refuses pending Tool 2 and field copy.
package field

import (
	"fmt"
	"slices"
	"time"

	"sautihealth.com/sauti/internal/location"
)

// Status is a closed field-status code.
type Status string

const (
	Arrived    Status = "arrived"
	Departed   Status = "departed"
	AtFacility Status = "at_facility"
)

// Next returns the next status a role may record given statuses already
// stored for that responder. A VHT records arrival only. A transporter
// records arrival, then departure, then arrival at the facility.
func Next(role string, recorded []Status) Status {
	has := func(s Status) bool { return slices.Contains(recorded, s) }
	switch {
	case !has(Arrived):
		return Arrived
	case role == "transporter" && !has(Departed):
		return Departed
	case role == "transporter" && !has(AtFacility):
		return AtFacility
	default:
		return ""
	}
}

// Allowed reports whether status is the next legal step.
func Allowed(role string, recorded []Status, status Status) error {
	want := Next(role, recorded)
	if want == "" {
		return fmt.Errorf("field: no further status for this responder")
	}
	if status != want {
		return fmt.Errorf("field: report %s first", want)
	}
	return nil
}

// Implausible reports an arrival that is faster than minPerZone times the
// Chebyshev distance between the responder's stage and the incident zone.
// Distance 0 is never flagged. An arrival exactly at the bound is plausible.
// A missing place yields false (never a false flag). The flag never moves T5.
func Implausible(acceptedAt, arrivedAt time.Time, from, to *location.Cell, minPerZone time.Duration) bool {
	if from == nil || to == nil || minPerZone <= 0 || arrivedAt.Before(acceptedAt) {
		return false
	}
	dist := from.Chebyshev(*to)
	if dist == 0 {
		return false
	}
	bound := time.Duration(dist) * minPerZone
	return arrivedAt.Sub(acceptedAt) < bound
}

// Tool2Code is a pending outcome or action code. Labels stay PENDING-TOOL2.
type Tool2Code struct {
	Code  string
	Label string
}

// PendingTool2 is the closed placeholder list. These codes are not clinical
// Tool 2 content. Production refuses them.
func PendingTool2() []Tool2Code {
	return []Tool2Code{
		{Code: "pending_tool2_outcome_1", Label: "PENDING-TOOL2"},
		{Code: "pending_tool2_outcome_2", Label: "PENDING-TOOL2"},
		{Code: "pending_tool2_action_1", Label: "PENDING-TOOL2"},
	}
}

// ValidPendingTool2 reports whether code is one of the placeholder codes.
func ValidPendingTool2(code string) bool {
	for _, c := range PendingTool2() {
		if c.Code == code {
			return true
		}
	}
	return false
}
