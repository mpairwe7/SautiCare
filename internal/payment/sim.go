package payment

import (
	"errors"
	"fmt"
	"sync"
)

// ErrUnknownReference reports that the provider has no record of a reference.
var ErrUnknownReference = errors.New("payment: unknown reference")

// Simulator is the lab/dev mobile-money stand-in. It never contacts MoMo,
// Airtel, Flutterwave, Pesapal or a telco, and it is refused in production.
type Simulator struct {
	mu    sync.Mutex
	byRef map[string]Record
	force Status

	forcePINFail           bool
	forceMandateIncomplete bool
	forceSMSLinkFail       bool
	SubmitCalls            int
	QueryCalls             int
}

// NewSimulator returns an empty in-memory provider.
func NewSimulator() *Simulator {
	return &Simulator{byRef: map[string]Record{}}
}

// Force sets the next Submit result. Empty restores the rail default.
func (s *Simulator) Force(st Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.force = st
}

// ForcePINFail makes the aggregator PIN rail fail the next prompt.
func (s *Simulator) ForcePINFail(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forcePINFail = v
}

// ForceMandateIncomplete makes mandate completion drop off.
func (s *Simulator) ForceMandateIncomplete(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forceMandateIncomplete = v
}

// ForceSMSLinkFail makes the SMS+payment-link path fail.
func (s *Simulator) ForceSMSLinkFail(v bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forceSMSLinkFail = v
}

// Disburse records a payout before returning a provider result. It keeps
// the original lab API used by cmd/payments.
func (s *Simulator) Disburse(p Payout) (Payout, error) {
	if err := ValidateCreate(p); err != nil {
		return Payout{}, err
	}
	if looksLikePhone(p.Reference) || looksLikePhone(p.ResponderID) {
		return Payout{}, fmt.Errorf("payment: payload must not carry a phone number")
	}
	s.mu.Lock()
	if existing, ok := s.byRef[p.Reference]; ok {
		s.mu.Unlock()
		if existing.PartyID != p.ResponderID || existing.AmountUGX != p.AmountUGX {
			return Payout{}, fmt.Errorf("payment: reference %q does not match the stored payment", p.Reference)
		}
		return Payout{Reference: existing.Reference, ResponderID: existing.PartyID, AmountUGX: existing.AmountUGX, Status: existing.Status, Attempts: existing.Attempts}, nil
	}
	s.mu.Unlock()
	st, err := s.Submit(Request{
		Reference: p.Reference,
		Direction: DirectionPayout,
		Workflow:  WorkflowDirectMoMo,
		PartyID:   p.ResponderID,
		AmountUGX: p.AmountUGX,
	})
	if err != nil {
		return Payout{}, err
	}
	s.mu.Lock()
	rec := s.byRef[p.Reference]
	s.mu.Unlock()
	return Payout{Reference: rec.Reference, ResponderID: rec.PartyID, AmountUGX: rec.AmountUGX, Status: st, Attempts: rec.Attempts}, nil
}

// Submit records the attempt and returns a rail-specific lab result.
func (s *Simulator) Submit(req Request) (Status, error) {
	if err := ValidateRequest(req); err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	attempts := 1
	if existing, ok := s.byRef[req.Reference]; ok {
		if existing.PartyID != req.PartyID || existing.AmountUGX != req.AmountUGX || (req.Direction != "" && existing.Direction != req.Direction) || existing.Network != req.Network {
			return "", fmt.Errorf("payment: reference %q does not match the stored payment", req.Reference)
		}
		switch existing.Status {
		case StatusSucceeded, StatusUnknown, StatusPending:
			// Spec §7 item 3: a timeout or unknown result is queried by
			// reference, never re-sent. Succeeded stays idempotent.
			return existing.Status, nil
		}
		attempts = existing.Attempts + 1
	}
	s.SubmitCalls++
	st := StatusSucceeded
	if s.force != "" {
		st = s.force
	} else {
		switch req.Workflow {
		case WorkflowAggregatorPIN:
			if s.forcePINFail {
				st = StatusFailed
			}
		case WorkflowMandateTelco:
			// A real mandate may debit. Without one, SMS+link stays failed
			// unless a test forces success. Auto-debit is never faked.
			if req.MandateActive {
				if s.forceMandateIncomplete {
					st = StatusFailed
				}
			} else {
				// No real mandate: SMS+payment-link fails. Auto-debit is never faked.
				st = StatusFailed
			}
		}
	}
	s.byRef[req.Reference] = Record{
		Reference: req.Reference,
		Direction: req.Direction,
		Workflow:  req.Workflow,
		Network:   req.Network,
		PartyID:   req.PartyID,
		AmountUGX: req.AmountUGX,
		Status:    st,
		Attempts:  attempts,
	}
	return st, nil
}

// Query settles a reference. Unknown becomes succeeded in the lab default.
func (s *Simulator) Query(ref string) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.QueryCalls++
	rec, ok := s.byRef[ref]
	if !ok {
		return "", fmt.Errorf("%w %q", ErrUnknownReference, ref)
	}
	if rec.Status == StatusUnknown {
		rec.Status = StatusSucceeded
		s.byRef[ref] = rec
	}
	return rec.Status, nil
}

// StatusQuery settles an unknown payout by reference.
func (s *Simulator) StatusQuery(ref string) (Payout, error) {
	st, err := s.Query(ref)
	if err != nil {
		return Payout{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := s.byRef[ref]
	return Payout{Reference: rec.Reference, ResponderID: rec.PartyID, AmountUGX: rec.AmountUGX, Status: st, Attempts: rec.Attempts}, nil
}
