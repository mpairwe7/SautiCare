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
