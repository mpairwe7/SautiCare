package payment

import (
	"fmt"
	"sync"
)

// Ledger persists a payment reference before any provider call.
type Ledger interface {
	Persist(rec Record) error
	Get(ref string) (Record, bool)
	Update(rec Record) error
	Open() []Record
}

// MemoryLedger is the lab/dev in-memory store. Production payout tables wait
// for a DPO-signed record kind (hard constraint 12).
type MemoryLedger struct {
	mu      sync.Mutex
	byRef   map[string]Record
	failPut error
}

// NewMemoryLedger returns an empty lab ledger.
func NewMemoryLedger() *MemoryLedger {
	return &MemoryLedger{byRef: map[string]Record{}}
}

// FailPersist injects a persist error so tests can prove no provider call.
func (m *MemoryLedger) FailPersist(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failPut = err
}

// Persist stores the reference in pending state before the first provider call.
func (m *MemoryLedger) Persist(rec Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.failPut != nil {
		return m.failPut
	}
	if rec.Reference == "" {
		return fmt.Errorf("payment: reference is required")
	}
	if _, ok := m.byRef[rec.Reference]; ok {
		return fmt.Errorf("payment: reference %q already stored", rec.Reference)
	}
	m.byRef[rec.Reference] = rec
	return nil
}

// Get returns a stored record.
func (m *MemoryLedger) Get(ref string) (Record, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.byRef[ref]
	return rec, ok
}

// Update replaces a stored record.
func (m *MemoryLedger) Update(rec Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.byRef[rec.Reference]
	if !ok {
		return fmt.Errorf("payment: unknown reference %q", rec.Reference)
	}
	if cur.Status == StatusSucceeded && rec.Status != StatusSucceeded {
		return fmt.Errorf("payment: succeeded reference %q is terminal", rec.Reference)
	}
	m.byRef[rec.Reference] = rec
	return nil
}

// Open returns pending, unknown and failed records, including those already
// in the manual queue so reconciliation can still settle them by reference.
func (m *MemoryLedger) Open() []Record {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Record
	for _, rec := range m.byRef {
		if rec.Status == StatusPending || rec.Status == StatusUnknown || rec.Status == StatusFailed {
			out = append(out, rec)
		}
	}
	return out
}
