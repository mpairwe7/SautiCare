package followup

import (
	"errors"
	"testing"
	"time"

	"sautihealth.com/sauti/internal/consent"
)

func TestScenario17ThreeFailedAttemptsAnd50hLateContact(t *testing.T) {
	t1 := time.Date(2026, 12, 18, 8, 0, 0, 0, time.UTC)

	st, n, late, err := NextState(StatusQueued, consent.StatusPending, 0, OutcomeNoAnswer, "", t1, t1.Add(24*time.Hour))
	if err != nil || st != StatusQueued || n != 1 || late {
		t.Fatalf("attempt 1 = (%s, %d, %v, %v)", st, n, late, err)
	}
	st, n, late, err = NextState(st, consent.StatusPending, n, OutcomeNoAnswer, "", t1, t1.Add(36*time.Hour))
	if err != nil || st != StatusQueued || n != 2 || late {
		t.Fatalf("attempt 2 = (%s, %d, %v, %v)", st, n, late, err)
	}
	st, n, late, err = NextState(st, consent.StatusPending, n, OutcomeNoAnswer, "", t1, t1.Add(44*time.Hour))
	if err != nil || st != StatusUntraceable || n != 3 || late {
		t.Fatalf("attempt 3 = (%s, %d, %v, %v)", st, n, late, err)
	}

	if _, _, _, err := NextState(StatusQueued, consent.StatusPending, 0, OutcomeCompleted, "alive_well", t1, t1.Add(50*time.Hour)); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("completed without consent = %v, want ErrConsentRequired", err)
	}
	if _, _, _, err := NextState(StatusUntraceable, consent.StatusConsented, 3, OutcomeCompleted, "alive_well", t1, t1.Add(50*time.Hour)); err == nil {
		t.Fatal("untraceable record past 3-attempt cap allowed contact")
	}
	st, n, late, err = NextState(StatusAwaiting, consent.StatusConsented, 2, OutcomeCompleted, "alive_well", t1, t1.Add(50*time.Hour))
	if err != nil || st != StatusCompleted || n != 3 || !late {
		t.Fatalf("50h late consented completion = (%s, %d, %v, %v)", st, n, late, err)
	}
	st, n, _, err = NextState(StatusQueued, consent.StatusConsented, 2, OutcomeReached, "", t1, t1.Add(24*time.Hour))
	if err != nil || st != StatusUntraceable || n != 3 {
		t.Fatalf("3rd attempt reached = (%s, %d, %v), want (untraceable, 3)", st, n, err)
	}
	if _, _, _, err := NextState(StatusWithdrawn, consent.StatusWithdrawn, 1, OutcomeReached, "", t1, t1.Add(25*time.Hour)); err == nil {
		t.Fatal("withdrawn record allowed contact")
	}
}
