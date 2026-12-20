package financing

import (
	"math"
	"os"
	"testing"
	"time"

	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/reporting"
)

func TestLoadRepositoryCostRates(t *testing.T) {
	raw, err := os.ReadFile("../../config/cost_rates.yaml")
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseCostRates(raw)
	if err != nil {
		t.Fatal(err)
	}
	if r.Currency != "UGX" || r.UGXPerUSD != 4480 || r.MoMoTransferFeeUGX != 1000 {
		t.Fatalf("rates = %+v", r)
	}
	bad := r
	bad.UGXPerUSD = 0
	if err := bad.Validate(); err == nil {
		t.Fatal("zero exchange rate accepted")
	}
}

func TestEvaluateUnitCostsAndFundingSourceAttribution(t *testing.T) {
	raw, err := os.ReadFile("../../config/cost_rates.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rates, err := ParseCostRates(raw)
	if err != nil {
		t.Fatal(err)
	}
	t1 := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	t5 := t1.Add(8 * time.Minute)
	t7 := t1.Add(22 * time.Minute)

	inputs := []IncidentCostInput{
		{Category: "obstetric", AgeBand: "age_18_59", Severity: incident.SevRed, DestinationFacility: "hc_1",
			TransportMode: reporting.TransportCommunity, ArrivalGrade: ArrivalGradeCorroborated, AuditRef: "seq:101",
			RespondersByRole: map[string]int{"vht": 1, "transporter": 1}, T1: t1, T5: &t5, T7: &t7},
		{Category: "trauma", AgeBand: "age_18_59", Severity: incident.SevRed,
			TransportMode: reporting.TransportCommunity, ArrivalGrade: ArrivalGradeCorroborated, AuditRef: "seq:102",
			RespondersByRole: map[string]int{"vht": 1}, ResolvedOnScene: true, T1: t1, T5: &t5},
		{Category: "acute_medical", AgeBand: "newborn", Severity: incident.SevYellow, DestinationFacility: "hc_2",
			TransportMode: reporting.TransportCommunity, ArrivalGrade: ArrivalGradeAttested, AuditRef: "seq:103",
			RespondersByRole: map[string]int{"transporter": 1}, FundingSource: FundingHDPRMNCAH, T1: t1, T5: &t5, T7: &t7},
	}

	ev, err := EvaluateUnitCosts(inputs, rates, 2, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !ev.ObservedOnly || ev.CallerFeeUGX != 0 {
		t.Fatalf("ObservedOnly=%v CallerFeeUGX=%d", ev.ObservedOnly, ev.CallerFeeUGX)
	}
	if ev.IncidentCount != 3 || ev.CorroboratedArrivals != 2 || ev.RMNCAHIncidents != 2 || ev.AmbulanceDispatchesSaved != 1 {
		t.Fatalf("counts = %+v", ev)
	}
	wantTelecom := int64(2*100 + 10*35 + 5*300)
	wantObs := wantTelecom + (5000 + 1000) + (10000 + 1000)
	wantTrauma := wantTelecom + (5000 + 1000)
	wantNewborn := wantTelecom + (10000 + 1000)
	if ev.ByFundingSource[FundingGoUPHCRBF].VariableCostUGX != wantObs {
		t.Fatalf("VHT+transporter variable cost = %d, want %d", ev.ByFundingSource[FundingGoUPHCRBF].VariableCostUGX, wantObs)
	}
	if ev.ByFundingSource[FundingThirdPartyMotor].VariableCostUGX != wantTrauma {
		t.Fatalf("VHT-only variable cost = %d, want %d", ev.ByFundingSource[FundingThirdPartyMotor].VariableCostUGX, wantTrauma)
	}
	if ev.ByFundingSource[FundingHDPRMNCAH].VariableCostUGX != wantNewborn {
		t.Fatalf("transporter-only variable cost = %d, want %d", ev.ByFundingSource[FundingHDPRMNCAH].VariableCostUGX, wantNewborn)
	}
	if ev.VariableCostPerRMNCAHIncidentUGX != (wantObs+wantNewborn)/2 {
		t.Fatalf("VariableCostPerRMNCAHIncidentUGX = %d, want %d", ev.VariableCostPerRMNCAHIncidentUGX, (wantObs+wantNewborn)/2)
	}

	zeroResp, err := EvaluateUnitCosts([]IncidentCostInput{{Category: "other", T1: t1}}, rates, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if zeroResp.VariableCostUGX != wantTelecom {
		t.Fatalf("zero-responder variable cost = %d, want telecom-only %d", zeroResp.VariableCostUGX, wantTelecom)
	}
	if _, err := EvaluateUnitCosts([]IncidentCostInput{{Category: "other", RespondersByRole: map[string]int{"vht": -1}, T1: t1}}, rates, 0, 0); err == nil {
		t.Fatal("negative role count accepted")
	}
	if _, err := EvaluateUnitCosts([]IncidentCostInput{{Category: "other", RespondersByRole: map[string]int{"unknown_role": 1}, T1: t1}}, rates, 0, 0); err == nil {
		t.Fatal("unknown role accepted")
	}
	if _, err := EvaluateUnitCosts(nil, rates, 0, 61489146912366); err == nil {
		t.Fatal("int64 overflow on trainedResponders accepted")
	}
	if _, err := EvaluateUnitCosts(nil, rates, math.MaxInt, 0); err == nil {
		t.Fatal("int64 overflow on monthsActive accepted")
	}
}

func TestBuildRBFClaimPackEnforcesVerificationGates(t *testing.T) {
	fy, _ := reporting.ParseFY("FY2026/27")
	t1 := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	t5 := t1.Add(8 * time.Minute)
	t7 := t1.Add(22 * time.Minute)
	gaz := location.File{
		Version: "test-1",
		Status:  location.StatusPlaceholder,
		Facilities: []location.Facility{
			{ID: "hc_1", MFLCode: "MFL-001", DHIS2OrgUnitID: "OU_HC1"},
		},
	}

	inputs := []IncidentCostInput{
		{Category: "obstetric", AgeBand: "age_18_59", Severity: incident.SevRed, DestinationFacility: "hc_1",
			ArrivalGrade: ArrivalGradeCorroborated, AuditRef: "seq:201", T1: t1, T5: &t5, T7: &t7},
		{Category: "acute_medical", AgeBand: "newborn", Severity: incident.SevRed, DestinationFacility: "hc_retired",
			FacilityOrgUnit: "OU_HIST_RET", FacilityMFLCode: "MFL-HIST",
			ArrivalGrade: ArrivalGradeCorroborated, AuditRef: "seq:202", T1: t1, T5: &t5, T7: &t7},
		{Category: "obstetric", AgeBand: "age_18_59", Severity: incident.SevRed, DestinationFacility: "hc_1",
			ArrivalGrade: ArrivalGradeAttested, AuditRef: "seq:203", T1: t1, T5: &t5, T7: &t7},
		{Category: "obstetric", AgeBand: "age_18_59", Severity: incident.SevRed, DestinationFacility: "hc_1",
			ArrivalGrade: ArrivalGradeCorroborated, AuditRef: "   ", T1: t1, T5: &t5, T7: &t7},
		{Category: "obstetric", AgeBand: "age_18_59", Severity: incident.SevRed, DestinationFacility: "hc_1",
			ArrivalGrade: ArrivalGradeCorroborated, AuditRef: "seq:205", T1: t1, T5: &t5},
	}

	pack, err := BuildRBFClaimPack(inputs, gaz, fy, 2)
	if err != nil {
		t.Fatal(err)
	}
	if pack.VerifiedTotal != 2 || pack.Excluded.UnverifiedArrival != 1 || pack.Excluded.MissingAuditRef != 1 || pack.Excluded.IncompleteFacilityArrival != 1 {
		t.Fatalf("claim pack = %+v", pack)
	}
	if len(pack.Claims) != 2 {
		t.Fatalf("claims = %+v, want 2", pack.Claims)
	}
	if pack.Claims[0].FacilityOrgUnit != "OU_HC1" || pack.Claims[0].FacilityMFLCode != "MFL-001" {
		t.Fatalf("claim[0] = %+v", pack.Claims[0])
	}
	if pack.Claims[1].FacilityOrgUnit != "OU_HIST_RET" || pack.Claims[1].FacilityMFLCode != "MFL-HIST" {
		t.Fatalf("historical facility claim[1] = %+v", pack.Claims[1])
	}
}
