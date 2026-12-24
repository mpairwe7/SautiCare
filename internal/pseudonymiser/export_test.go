package pseudonymiser

import (
	"testing"

	"sautihealth.com/sauti/internal/consent"
)

func TestExportRequiresConsentAndDropsIdentifiers(t *testing.T) {
	got, err := Export([]Record{
		{StudyID: "S-1", Severity: "red", Ward: "w01", Consented: true, Phone: "0772000111", Name: "Synthetic", IncidentID: "inc-1"},
		{StudyID: "S-2", Severity: "yellow", Ward: "w02", Consented: false, ConsentStatus: consent.StatusDeclined},
		{StudyID: "S-3", Severity: "green", Ward: "w03", ConsentStatus: consent.StatusWithdrawn, Consented: true},
		{StudyID: "S-4", Severity: "yellow", Ward: "w01", ConsentStatus: consent.StatusGuardianPermission},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("export = %+v", got)
	}
	for _, r := range got {
		if r.Phone != "" || r.Name != "" || r.IncidentID != "" {
			t.Fatalf("identifier left the export: %+v", r)
		}
	}
	if _, err := Export([]Record{{Severity: "red", Consented: true}}); err == nil {
		t.Fatal("missing study id accepted")
	}
}

func TestReplaySuppressionsDropsWithdrawnStudyIDs(t *testing.T) {
	got := ReplaySuppressions([]MEDS{
		{StudyID: "S-1", Severity: "red"},
		{StudyID: "S-2", Severity: "yellow"},
	}, []string{"S-2"})
	if len(got) != 1 || got[0].StudyID != "S-1" {
		t.Fatalf("replay = %+v", got)
	}
}
