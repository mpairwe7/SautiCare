package consent

import (
	"errors"
	"testing"
)

func TestConsentExportAndInterviewGates(t *testing.T) {
	for _, s := range []Status{StatusConsented, StatusGuardianPermission, StatusAssent} {
		if !s.ExportPermitted() || !s.InterviewAllowed() {
			t.Errorf("%s: want export and interview permitted", s)
		}
	}
	if !StatusWaiver.ExportPermitted() || StatusWaiver.InterviewAllowed() {
		t.Error("waiver: must permit export but never interview")
	}
	for _, s := range []Status{StatusPending, StatusDeclined, StatusWithdrawn, StatusLateContact} {
		if s.ExportPermitted() || s.InterviewAllowed() {
			t.Errorf("%s: must block export and interview", s)
		}
	}
}

func TestConsentValidationAndWithdrawnIsTerminal(t *testing.T) {
	if err := ValidatePair(StatusWaiver, ""); err == nil {
		t.Fatal("waiver without reason accepted")
	}
	if err := ValidatePair(StatusWaiver, WaiverDeceased); err != nil {
		t.Fatalf("valid waiver rejected: %v", err)
	}
	if err := ValidatePair(StatusConsented, WaiverDeceased); err == nil {
		t.Fatal("non-waiver with waiver reason accepted")
	}
	if err := CheckTransition(StatusWithdrawn, StatusConsented, ""); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("withdrawn -> consented = %v, want ErrInvalidTransition", err)
	}
	if err := CheckTransition(StatusWithdrawn, StatusWithdrawn, ""); err != nil {
		t.Fatalf("idempotent withdrawn failed: %v", err)
	}
	if err := CheckTransition(StatusPending, StatusConsented, ""); err != nil {
		t.Fatalf("pending -> consented failed: %v", err)
	}
}
