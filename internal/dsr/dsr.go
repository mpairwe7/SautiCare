// Package dsr models Data-Subject Request (R13: 14-day clock) and personal-data
// breach register (R12: 24h / 48h / 72h / 7d timers) lifecycles with zero
// personal data stored in domain structs (Hard Constraints 8 and 12).
package dsr

import (
	"fmt"
	"regexp"
	"slices"
	"time"
)

// StatutoryDeadline is the 14-day answer window for data-subject requests (R13).
const StatutoryDeadline = 14 * 24 * time.Hour

// RequestType classifies a data-subject request.
type RequestType string

const (
	TypeAccess          RequestType = "access"
	TypeRectification   RequestType = "rectification"
	TypeErasure         RequestType = "erasure"
	TypeWithdrawal      RequestType = "withdrawal"
	TypeObjection       RequestType = "objection"
	TypeReconsideration RequestType = "reconsideration"
)

// Status tracks a DSR through its lifecycle.
type Status string

const (
	StatusReceived   Status = "received"
	StatusVerifying  Status = "verifying"
	StatusInProgress Status = "in_progress"
	StatusCompleted  Status = "completed"
	StatusRejected   Status = "rejected"
)

var validTypes = []RequestType{TypeAccess, TypeRectification, TypeErasure, TypeWithdrawal, TypeObjection, TypeReconsideration}
var validStatuses = []Status{StatusReceived, StatusVerifying, StatusInProgress, StatusCompleted, StatusRejected}
var codePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}$`)

// Valid reports whether t is a known DSR type.
func (t RequestType) Valid() bool { return slices.Contains(validTypes, t) }

// Valid reports whether s is a known DSR status.
func (s Status) Valid() bool { return slices.Contains(validStatuses, s) }

// Terminal reports whether no further transitions are allowed from s.
func (s Status) Terminal() bool { return s == StatusCompleted || s == StatusRejected }

// DueAt returns the statutory 14-day deadline for a request received at t.
func DueAt(receivedAt time.Time) time.Time { return receivedAt.UTC().Add(StatutoryDeadline) }

// IsOverdue reports whether an open request has passed its statutory deadline.
func IsOverdue(s Status, dueAt, now time.Time) bool {
	return !s.Terminal() && now.UTC().After(dueAt.UTC())
}

// ValidateCreate checks DSR creation inputs. subjectRef must be an opaque code
// or hash (never a phone number or name).
func ValidateCreate(reqType RequestType, subjectRef string) error {
	if !reqType.Valid() {
		return fmt.Errorf("dsr: unknown request type %q", reqType)
	}
	if !codePattern.MatchString(subjectRef) {
		return fmt.Errorf("dsr: invalid opaque subject_ref %q", subjectRef)
	}
	return nil
}

// CanAdvance enforces forward progress through the DSR workflow.
func CanAdvance(from, to Status) bool {
	if !from.Valid() || !to.Valid() || from.Terminal() {
		return false
	}
	switch from {
	case StatusReceived:
		return to == StatusVerifying || to == StatusInProgress || to == StatusRejected
	case StatusVerifying:
		return to == StatusInProgress || to == StatusRejected
	case StatusInProgress:
		return to == StatusCompleted || to == StatusRejected
	default:
		return false
	}
}
