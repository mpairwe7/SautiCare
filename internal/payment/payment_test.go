package payment

import (
	"testing"
	"time"
)

func TestPayoutTaxonomyAndRetrySchedule(t *testing.T) {
	if err := ValidateCreate(Payout{Reference: "PAY-1", ResponderID: "r1", AmountUGX: 5000}); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCreate(Payout{Reference: "PAY-1", ResponderID: "r1", AmountUGX: 0}); err == nil {
		t.Fatal("zero amount accepted")
	}
	if d, ok := NextRetry(1); !ok || d != 5*time.Minute {
		t.Fatalf("first retry = %v %v", d, ok)
	}
	if _, ok := NextRetry(4); ok {
		t.Fatal("fourth retry should enter the manual queue")
	}
}

func TestSimulatorUnknownSettledByReference(t *testing.T) {
	sim := NewSimulator()
	sim.Force(StatusUnknown)
	p, err := sim.Disburse(Payout{Reference: "PAY-UNK", ResponderID: "r1", AmountUGX: 10000})
	if err != nil || p.Status != StatusUnknown {
		t.Fatalf("disburse unknown: %+v %v", p, err)
	}
	got, err := sim.StatusQuery("PAY-UNK")
	if err != nil || got.Status != StatusSucceeded {
		t.Fatalf("status query: %+v %v", got, err)
	}
	again, err := sim.Disburse(Payout{Reference: "PAY-UNK", ResponderID: "r1", AmountUGX: 10000})
	if err != nil || again.Status != StatusSucceeded {
		t.Fatalf("idempotent disburse: %+v %v", again, err)
	}
}

func TestUnknownDisburseIsNotResent(t *testing.T) {
	sim := NewSimulator()
	sim.Force(StatusUnknown)
	p, err := sim.Disburse(Payout{Reference: "PAY-UNK-R", ResponderID: "r1", AmountUGX: 10000})
	if err != nil || p.Status != StatusUnknown {
		t.Fatalf("disburse unknown: %+v %v", p, err)
	}
	again, err := sim.Disburse(Payout{Reference: "PAY-UNK-R", ResponderID: "r1", AmountUGX: 10000})
	if err != nil || again.Status != StatusUnknown {
		t.Fatalf("unknown re-disburse: %+v %v", again, err)
	}
	if sim.SubmitCalls != 1 {
		t.Fatalf("unknown payout re-sent: submits=%d", sim.SubmitCalls)
	}
}

func TestDisburseReturnsStoredFailedPayout(t *testing.T) {
	sim := NewSimulator()
	sim.Force(StatusFailed)
	first, err := sim.Disburse(Payout{Reference: "PAY-FAIL", ResponderID: "r1", AmountUGX: 5000})
	if err != nil || first.Status != StatusFailed || first.Attempts != 1 {
		t.Fatalf("first failed disburse: %+v %v", first, err)
	}
	sim.Force(StatusSucceeded)
	again, err := sim.Disburse(Payout{Reference: "PAY-FAIL", ResponderID: "r1", AmountUGX: 5000})
	if err != nil || again.Status != StatusFailed || again.Attempts != 1 || again.ResponderID != "r1" {
		t.Fatalf("repeat disburse replaced stored failure: %+v %v", again, err)
	}
	if sim.SubmitCalls != 1 {
		t.Fatalf("repeat disburse submitted again: submits=%d", sim.SubmitCalls)
	}
}

func TestSimulatorRetryIncrementsAttempts(t *testing.T) {
	sim := NewSimulator()
	sim.Force(StatusFailed)
	if _, err := sim.Submit(Request{Reference: "PAY-ATT", Direction: DirectionPayout, Workflow: WorkflowDirectMoMo, PartyID: "r1", AmountUGX: 5000}); err != nil {
		t.Fatal(err)
	}
	sim.Force("")
	st, err := sim.Submit(Request{Reference: "PAY-ATT", Direction: DirectionPayout, Workflow: WorkflowDirectMoMo, PartyID: "r1", AmountUGX: 5000})
	if err != nil || st != StatusSucceeded {
		t.Fatalf("retry submit: %s %v", st, err)
	}
	got, err := sim.StatusQuery("PAY-ATT")
	if err != nil || got.Attempts != 2 {
		t.Fatalf("attempts = %+v %v, want 2", got, err)
	}
}

func TestDisburseReturnsStoredPayout(t *testing.T) {
	sim := NewSimulator()
	first, err := sim.Disburse(Payout{Reference: "PAY-1", ResponderID: "r1", AmountUGX: 5000})
	if err != nil || first.Status != StatusSucceeded {
		t.Fatalf("first disburse: %+v %v", first, err)
	}
	if _, err := sim.Disburse(Payout{Reference: "PAY-1", ResponderID: "r2", AmountUGX: 10000}); err == nil {
		t.Fatal("mismatched redisburse accepted")
	}
	got, err := sim.StatusQuery("PAY-1")
	if err != nil || got.ResponderID != "r1" || got.AmountUGX != 5000 {
		t.Fatalf("stored payout = %+v %v", got, err)
	}
}
