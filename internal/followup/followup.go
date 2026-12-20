// Package followup models Tool 4 follow-up interviews with consent-first
// ordering, a three-attempt schedule, and the 50-hour late-contact flag
// (Scenario 17; roadmap phase 6). Tool 4 scripts remain placeholder/pending
// until clinical approval (Hard Constraint 3).
package followup

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"sautihealth.com/sauti/internal/consent"
)

const (
	// MaxAttempts is the pilot cap before escalating as untraceable (Scenario 17).
	MaxAttempts = 3
	// LateContactThreshold marks contacts made after 48h (50h in Scenario 17).
	LateContactThreshold = 48 * time.Hour
	// Tool4Status signals that clinical interview scripts are pending approval.
	Tool4Status = "pending"
)

// Status tracks a Tool 4 follow-up record.
type Status string

const (
	StatusQueued      Status = "queued"
	StatusAwaiting    Status = "awaiting_consent"
	StatusCompleted   Status = "completed"
	StatusUntraceable Status = "untraceable"
	StatusDeclined    Status = "declined"
	StatusWithdrawn   Status = "withdrawn"
)

// AttemptOutcome records the result of one coordinator follow-up call.
type AttemptOutcome string

const (
	OutcomeNoAnswer  AttemptOutcome = "no_answer"
	OutcomeReached   AttemptOutcome = "reached"
	OutcomeCompleted AttemptOutcome = "completed"
	OutcomeDeclined  AttemptOutcome = "declined"
)

var validStatuses = []Status{StatusQueued, StatusAwaiting, StatusCompleted, StatusUntraceable, StatusDeclined, StatusWithdrawn}
var validOutcomes = []AttemptOutcome{OutcomeNoAnswer, OutcomeReached, OutcomeCompleted, OutcomeDeclined}
var codePattern = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

// ErrConsentRequired prevents recording Tool 4 interview completion before
// consent is obtained (consent-first ordering).
var ErrConsentRequired = errors.New("followup: consent must be granted before completing Tool 4 interview")

// Valid reports whether s is a recognised follow-up status.
func (s Status) Valid() bool { return slices.Contains(validStatuses, s) }

// Valid reports whether o is a recognised attempt outcome.
func (o AttemptOutcome) Valid() bool { return slices.Contains(validOutcomes, o) }

// IsLateContact reports whether a contact happened past the 48h window.
func IsLateContact(t1, contactedAt time.Time) bool {
	return contactedAt.UTC().Sub(t1.UTC()) > LateContactThreshold
}

// NextState evaluates the pure Tool 4 transition after one follow-up attempt.
func NextState(current Status, cs consent.Status, attempts int, outcome AttemptOutcome, outcomeCode string, t1, now time.Time) (next Status, newAttempts int, late bool, err error) {
	if !current.Valid() || !outcome.Valid() || !cs.Valid() {
		return "", 0, false, fmt.Errorf("followup: invalid state (%s, %s, %s)", current, cs, outcome)
	}
	if outcomeCode != "" && !codePattern.MatchString(outcomeCode) {
		return "", 0, false, fmt.Errorf("followup: invalid outcome_code %q", outcomeCode)
	}
	if current == StatusWithdrawn || current == StatusCompleted || current == StatusDeclined || current == StatusUntraceable || cs == consent.StatusWithdrawn {
		return "", 0, false, errors.New("followup: closed, untraceable, or withdrawn record cannot be contacted")
	}
	if attempts >= MaxAttempts {
		return "", 0, false, fmt.Errorf("followup: maximum of %d attempts already reached", MaxAttempts)
	}
	if outcome == OutcomeCompleted && !cs.InterviewAllowed() {
		return "", 0, false, ErrConsentRequired
	}
	newAttempts = attempts + 1
	late = IsLateContact(t1, now)
	switch outcome {
	case OutcomeCompleted:
		return StatusCompleted, newAttempts, late, nil
	case OutcomeDeclined:
		return StatusDeclined, newAttempts, late, nil
	case OutcomeReached:
		if newAttempts >= MaxAttempts {
			return StatusUntraceable, newAttempts, late, nil
		}
		if !cs.InterviewAllowed() {
			return StatusAwaiting, newAttempts, late, nil
		}
		return StatusQueued, newAttempts, late, nil
	case OutcomeNoAnswer:
		if newAttempts >= MaxAttempts {
			return StatusUntraceable, newAttempts, late, nil
		}
		return StatusQueued, newAttempts, late, nil
	default:
		return "", 0, false, fmt.Errorf("followup: unhandled outcome %q", outcome)
	}
}
