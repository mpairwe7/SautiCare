package dsr

import (
	"testing"
	"time"
)

func TestDSRClockAndTransitions(t *testing.T) {
	received := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	due := DueAt(received)
	if !due.Equal(time.Date(2026, 12, 15, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("DueAt = %v", due)
	}
	if IsOverdue(StatusReceived, due, due.Add(-time.Second)) {
		t.Fatal("reported overdue before deadline")
	}
	if !IsOverdue(StatusReceived, due, due.Add(time.Second)) {
		t.Fatal("missed overdue open request")
	}
	if IsOverdue(StatusCompleted, due, due.Add(time.Hour)) {
		t.Fatal("completed request flagged overdue")
	}
	if !CanAdvance(StatusReceived, StatusVerifying) || !CanAdvance(StatusInProgress, StatusCompleted) {
		t.Fatal("valid DSR transition rejected")
	}
	if CanAdvance(StatusCompleted, StatusInProgress) || CanAdvance(StatusRejected, StatusVerifying) {
		t.Fatal("terminal DSR transition accepted")
	}
	if err := ValidateCreate(TypeWithdrawal, "study-abc123"); err != nil {
		t.Fatalf("valid DSR create failed: %v", err)
	}
	if err := ValidateCreate(TypeAccess, "bad ref with spaces!"); err == nil {
		t.Fatal("unsafe subject_ref accepted")
	}
}

func TestBreachTimersAndProgression(t *testing.T) {
	at := time.Date(2026, 12, 20, 6, 0, 0, 0, time.UTC)
	timers := ComputeBreachTimers(at)
	if timers.Due24h.Sub(at) != 24*time.Hour ||
		timers.Due48h.Sub(at) != 48*time.Hour ||
		timers.Due72h.Sub(at) != 72*time.Hour ||
		timers.Due7d.Sub(at) != 7*24*time.Hour {
		t.Fatalf("timers = %+v", timers)
	}
	if !CanAdvanceBreach(BreachOpen, BreachContained) || !CanAdvanceBreach(BreachContained, BreachNotifiedAuthority) {
		t.Fatal("valid breach transition rejected")
	}
	if CanAdvanceBreach(BreachNotifiedAuthority, BreachContained) || CanAdvanceBreach(BreachClosed, BreachOpen) {
		t.Fatal("backward or post-close breach transition accepted")
	}
}
