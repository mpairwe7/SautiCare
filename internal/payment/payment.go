// Package payment is the payout bounded context: a closed status taxonomy
// including unknown, three payment rails, and a lab simulator. Live MTN
// MoMo and Airtel Money credentials are not used here. Production refuses
// to start without a real provider and OpenBao keys (ADR-0057, ADR-0059).
package payment

import (
	"fmt"
	"slices"
	"time"
)

// Status is the provider-facing payout state. Unknown is settled by a status
// query by reference; retries run at 5, 30 and 60 minutes before the manual queue.
type Status string

const (
	StatusPending   Status = "pending"
	StatusSucceeded Status = "succeeded"
	StatusFailed    Status = "failed"
	StatusUnknown   Status = "unknown"
)

var validStatuses = []Status{StatusPending, StatusSucceeded, StatusFailed, StatusUnknown}

// RetryAfter is the retry schedule after an unknown or failed provider call.
var RetryAfter = []time.Duration{5 * time.Minute, 30 * time.Minute, 60 * time.Minute}

// Payout is a coded disbursement record. It never holds a phone number.
type Payout struct {
	Reference   string
	ResponderID string
	AmountUGX   int64
	Status      Status
	Attempts    int
}

// Valid reports whether s is a known payout status.
func (s Status) Valid() bool { return slices.Contains(validStatuses, s) }

// ValidateCreate checks coded payout inputs.
func ValidateCreate(p Payout) error {
	if p.Reference == "" || p.ResponderID == "" {
		return fmt.Errorf("payment: reference and responder id are required")
	}
	if p.AmountUGX <= 0 {
		return fmt.Errorf("payment: amount must be positive")
	}
	return nil
}

// NextRetry returns the wait before attempt n (1-based) or false when the
// payout should enter the manual queue.
func NextRetry(attempt int) (time.Duration, bool) {
	if attempt < 1 || attempt > len(RetryAfter) {
		return 0, false
	}
	return RetryAfter[attempt-1], true
}
