package payment

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

// Provider is a payment rail adapter. Lab uses the simulator. Production
// refuses to start without OpenBao and live credentials.
type Provider interface {
	Submit(req Request) (Status, error)
	Query(ref string) (Status, error)
}

// Discrepancy is a nightly reconciliation mismatch, keyed by reference.
type Discrepancy struct {
	Reference string
	Ledger    Status
	Provider  Status
}

// Engine runs persist-before-call, retries and reconciliation.
type Engine struct {
	mu        sync.Mutex
	Rails     Rails
	Ledger    Ledger
	Provider  Provider
	LabDirect bool
	now       func() time.Time
}

func (e *Engine) clock() time.Time {
	if e.now != nil {
		return e.now()
	}
	return time.Now()
}

// NewLabEngine returns a lab engine with the in-memory ledger and simulator.
func NewLabEngine() *Engine {
	return &Engine{
		Rails:     LabDefaults(),
		Ledger:    NewMemoryLedger(),
		Provider:  NewSimulator(),
		LabDirect: true,
	}
}

func (e *Engine) selectCtx(req Request) SelectContext {
	return SelectContext{
		Direction:               req.Direction,
		Capability:              req.Capability,
		Network:                 req.Network,
		MandateActive:           req.MandateActive,
		LabCollection:           req.LabCollection,
		AllowUncontractedDirect: e.LabDirect,
	}
}

// Execute stores the reference, then calls the provider once. A later
// timeout or unknown result is settled by Query, never by a new reference.
func (e *Engine) Execute(req Request) (Record, AuditEvent, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := ValidateRequest(req); err != nil {
		return Record{}, AuditEvent{}, err
	}
	if req.Direction == "" {
		req.Direction = DirectionPayout
	}
	wf, err := Select(e.selectCtx(req), e.Rails)
	if err != nil {
		return Record{}, AuditEvent{}, err
	}
	req.Workflow = wf
	if existing, ok := e.Ledger.Get(req.Reference); ok {
		if err := sameInstruction(existing, req); err != nil {
			return existing, AuditFrom(existing), err
		}
		return e.settleExisting(existing, req)
	}
	rec := Record{
		Reference: req.Reference,
		Direction: req.Direction,
		Workflow:  wf,
		Network:   req.Network,
		PartyID:   req.PartyID,
		AmountUGX: req.AmountUGX,
		Status:    StatusPending,
	}
	if err := e.Ledger.Persist(rec); err != nil {
		return Record{}, AuditEvent{}, fmt.Errorf("payment: persist before provider: %w", err)
	}
	return e.submit(rec, req)
}

func (e *Engine) settleExisting(existing Record, req Request) (Record, AuditEvent, error) {
	switch existing.Status {
	case StatusSucceeded:
		return existing, AuditFrom(existing), nil
	case StatusPending:
		// Persist-before-call: a crash between store and the first provider
		// call leaves pending with Attempts==0. Query first; submit only when
		// the provider has no record of that reference.
		if existing.Attempts == 0 {
			st, err := e.Provider.Query(existing.Reference)
			if errors.Is(err, ErrUnknownReference) {
				return e.submit(existing, req)
			}
			if err != nil {
				// Keep pending with Attempts==0 so a later recovery can still
				// query by reference and submit once if the provider has no record.
				return existing, AuditFrom(existing), err
			}
			existing.Status = st
			if existing.Attempts == 0 {
				existing.Attempts = 1
			}
			if existing.LastAttemptAt.IsZero() {
				existing.LastAttemptAt = e.clock()
			}
			if uerr := e.Ledger.Update(existing); uerr != nil {
				return existing, AuditFrom(existing), uerr
			}
			return existing, AuditFrom(existing), nil
		}
		return e.query(existing)
	case StatusUnknown:
		st, err := e.Provider.Query(existing.Reference)
		if errors.Is(err, ErrUnknownReference) {
			// The provider has no record of this reference, so the stored
			// instruction was never accepted. Recover by submitting once.
			return e.submit(existing, req)
		}
		if err != nil {
			existing.Status = StatusUnknown
			_ = e.Ledger.Update(existing)
			return existing, AuditFrom(existing), err
		}
		existing.Status = st
		if st == StatusUnknown {
			if _, ok := NextRetry(existing.Attempts); !ok {
				existing.ManualQueue = true
			}
		}
		if uerr := e.Ledger.Update(existing); uerr != nil {
			return existing, AuditFrom(existing), uerr
		}
		return existing, AuditFrom(existing), nil
	case StatusFailed:
		if existing.ManualQueue {
			return existing, AuditFrom(existing), nil
		}
		wait, ok := NextRetry(existing.Attempts)
		if !ok {
			existing.ManualQueue = true
			_ = e.Ledger.Update(existing)
			return existing, AuditFrom(existing), nil
		}
		if !existing.LastAttemptAt.IsZero() && e.clock().Before(existing.LastAttemptAt.Add(wait)) {
			return existing, AuditFrom(existing), nil
		}
		return e.submit(existing, req)
	default:
		return existing, AuditFrom(existing), nil
	}
}

func (e *Engine) submit(rec Record, req Request) (Record, AuditEvent, error) {
	st, err := e.Provider.Submit(req)
	rec.Attempts++
	rec.LastAttemptAt = e.clock()
	if err != nil || st == StatusUnknown || st == "" {
		rec.Status = StatusUnknown
		if uerr := e.Ledger.Update(rec); uerr != nil {
			return rec, AuditFrom(rec), uerr
		}
		return e.query(rec)
	}
	rec.Status = st
	if st == StatusFailed && rec.Workflow == WorkflowAggregatorPIN && e.Rails.Aggregator.ReminderThenPIN && !e.Rails.Aggregator.AutoDebit {
		rec.ReminderSent = true
	}
	if st == StatusFailed {
		if _, ok := NextRetry(rec.Attempts); !ok {
			rec.ManualQueue = true
		}
	}
	if uerr := e.Ledger.Update(rec); uerr != nil {
		return rec, AuditFrom(rec), uerr
	}
	return rec, AuditFrom(rec), nil
}

func (e *Engine) query(rec Record) (Record, AuditEvent, error) {
	st, err := e.Provider.Query(rec.Reference)
	if err != nil {
		rec.Status = StatusUnknown
		_ = e.Ledger.Update(rec)
		return rec, AuditFrom(rec), err
	}
	rec.Status = st
	if st == StatusUnknown {
		if _, ok := NextRetry(rec.Attempts); !ok {
			rec.ManualQueue = true
		}
	}
	if uerr := e.Ledger.Update(rec); uerr != nil {
		return rec, AuditFrom(rec), uerr
	}
	return rec, AuditFrom(rec), nil
}

// sameInstruction reports whether a retry matches the stored payment.
func sameInstruction(rec Record, req Request) error {
	dir := req.Direction
	if dir == "" {
		dir = DirectionPayout
	}
	if rec.PartyID != req.PartyID || rec.AmountUGX != req.AmountUGX || rec.Direction != dir {
		return fmt.Errorf("payment: reference %q does not match the stored payment", rec.Reference)
	}
	if rec.Workflow != "" && req.Workflow != "" && rec.Workflow != req.Workflow {
		return fmt.Errorf("payment: reference %q does not match the stored rail", rec.Reference)
	}
	if rec.Network != req.Network {
		return fmt.Errorf("payment: reference %q does not match the stored network", rec.Reference)
	}
	return nil
}

// Reconcile queries every open reference. It never issues a second
// disbursement for the same reference.
func (e *Engine) Reconcile() ([]Discrepancy, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []Discrepancy
	for _, rec := range e.Ledger.Open() {
		st, err := e.Provider.Query(rec.Reference)
		if err != nil {
			out = append(out, Discrepancy{Reference: rec.Reference, Ledger: rec.Status, Provider: StatusUnknown})
			continue
		}
		if st != rec.Status {
			out = append(out, Discrepancy{Reference: rec.Reference, Ledger: rec.Status, Provider: st})
			rec.Status = st
			if uerr := e.Ledger.Update(rec); uerr != nil {
				return out, uerr
			}
		}
	}
	return out, nil
}
