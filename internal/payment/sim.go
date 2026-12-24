package payment

import (
	"fmt"
	"sync"
)

// Simulator is the lab/dev mobile-money stand-in. It never contacts MoMo or
// Airtel, and it is refused in production.
type Simulator struct {
	mu    sync.Mutex
	byRef map[string]Payout
	force Status
}

// NewSimulator returns an empty in-memory provider.
func NewSimulator() *Simulator {
	return &Simulator{byRef: map[string]Payout{}}
}

// Force sets the next Disburse result. Empty restores success.
func (s *Simulator) Force(st Status) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.force = st
}

// Disburse records a payout before returning a provider result.
func (s *Simulator) Disburse(p Payout) (Payout, error) {
	if err := ValidateCreate(p); err != nil {
		return Payout{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if existing, ok := s.byRef[p.Reference]; ok {
		return existing, nil
	}
	p.Attempts = 1
	if s.force != "" {
		p.Status = s.force
	} else {
		p.Status = StatusSucceeded
	}
	s.byRef[p.Reference] = p
	return p, nil
}

// StatusQuery settles an unknown payout by reference.
func (s *Simulator) StatusQuery(ref string) (Payout, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.byRef[ref]
	if !ok {
		return Payout{}, fmt.Errorf("payment: unknown reference %q", ref)
	}
	if p.Status == StatusUnknown {
		p.Status = StatusSucceeded
		s.byRef[ref] = p
	}
	return p, nil
}
