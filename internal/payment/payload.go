package payment

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

// Request is a coded payment attempt. It never holds a phone number (R15).
type Request struct {
	Reference     string
	Direction     Direction
	Capability    Capability
	Workflow      WorkflowKind
	Network       Network
	PartyID       string
	AmountUGX     int64
	MandateActive bool
	LabCollection bool
}

// Record is the persisted payment state. Payload fields stay minimal.
type Record struct {
	Reference     string
	Direction     Direction
	Workflow      WorkflowKind
	Network       Network
	PartyID       string
	AmountUGX     int64
	Status        Status
	Attempts      int
	ManualQueue   bool
	ReminderSent  bool
	LastAttemptAt time.Time
}

// AuditEvent is a metrics/audit row with no phone number.
type AuditEvent struct {
	Reference string
	Direction Direction
	Workflow  WorkflowKind
	Status    Status
	Network   Network
}

// ProviderPayload is the minimal provider body. Wallet lookup happens in
// the adapter from a coded party id, never from this payload.
type ProviderPayload struct {
	Reference string
	AmountUGX int64
	Currency  string
	Direction Direction
	Workflow  WorkflowKind
	Network   Network
	PartyID   string
}

func looksLikePhone(s string) bool {
	digits := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			digits++
			if digits >= 9 {
				return true
			}
			continue
		}
		if r == '+' || r == ' ' || r == '-' {
			continue
		}
		digits = 0
	}
	return false
}

// ValidateRequest checks coded inputs and rejects phone-like identifiers.
func ValidateRequest(req Request) error {
	if req.Reference == "" || req.PartyID == "" {
		return fmt.Errorf("payment: reference and party id are required")
	}
	if req.AmountUGX <= 0 {
		return fmt.Errorf("payment: amount must be positive")
	}
	if looksLikePhone(req.Reference) || looksLikePhone(req.PartyID) {
		return fmt.Errorf("payment: payload must not carry a phone number")
	}
	if strings.Contains(strings.ToLower(req.PartyID), "phone") {
		return fmt.Errorf("payment: payload must not carry a phone number")
	}
	return nil
}

// MinimalPayload builds the R15 provider body.
func MinimalPayload(rec Record) ProviderPayload {
	return ProviderPayload{
		Reference: rec.Reference,
		AmountUGX: rec.AmountUGX,
		Currency:  "UGX",
		Direction: rec.Direction,
		Workflow:  rec.Workflow,
		Network:   rec.Network,
		PartyID:   rec.PartyID,
	}
}

// AuditFrom returns a phone-free audit event.
func AuditFrom(rec Record) AuditEvent {
	return AuditEvent{
		Reference: rec.Reference,
		Direction: rec.Direction,
		Workflow:  rec.Workflow,
		Status:    rec.Status,
		Network:   rec.Network,
	}
}
