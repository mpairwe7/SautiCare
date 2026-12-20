package financing

import (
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
			RespondersAttended: 2, T1: t1, T5: &t5, T7: &t7},
		{Category: "trauma", AgeBand: "age_18_59", Severity: incident.SevRed,
			TransportMode: reporting.TransportCommunity, ArrivalGrade: ArrivalGradeCorroborated, AuditRef: "seq:102",
			RespondersAttended: 1, ResolvedOnScene: true, T1: t1, T5: &t5},
		{Category: "acute_medical", AgeBand: "newborn", Severity: incident.SevYellow, DestinationFacility: "hc_2",
			TransportMode: reporting.TransportCommunity, ArrivalGrade: ArrivalGradeAttested, AuditRef: "seq:103",
			RespondersAttended: 2, FundingSource: FundingHDPRMNCAH, T1: t1, T5: &t5, T7: &t7},
	}

	ev, err := EvaluateUnitCosts(inputs, rates, 2, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !ev.ObservedOnly || ev.CallerFeeUGX != 0 {
		t.Fatalf("ObservedOnly=%v CallerFeeUGX=%d (must be observed-only and zero caller fee)", ev.ObservedOnly, ev.CallerFeeUGX)
	}
	if ev.IncidentCount != 3 || ev.CorroboratedArrivals != 2 || ev.RMNCAHIncidents != 2 || ev.AmbulanceDispatchesSaved != 1 {
		t.Fatalf("counts = %+v", ev)
	}
	if ev.TotalCostUGX <= 0 || ev.CostPerIncidentUGX <= 0 || ev.TotalCostUSD <= 0 || ev.VariableCostPerRMNCAHIncidentUGX <= 0 {
		t.Fatalf("costs = %+v", ev)
	}
	if ev.ByFundingSource[FundingGoUPHCRBF].Incidents != 1 ||
		ev.ByFundingSource[FundingThirdPartyMotor].Incidents != 1 ||
		ev.ByFundingSource[FundingHDPRMNCAH].Incidents != 1 {
		t.Fatalf("funding source split = %+v", ev.ByFundingSource)
	}

	zeroResp, err := EvaluateUnitCosts([]IncidentCostInput{{Category: "other", RespondersAttended: 0, T1: t1}}, rates, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	wantTelecom := rates.AvgUSSDSessionsPerIncident*rates.USSDSessionUGX +
		rates.AvgSMSPerIncident*rates.SMSUGX +
		rates.AvgVoiceMinutesPerIncident*rates.VoiceMinuteUGX
	if zeroResp.VariableCostUGX != wantTelecom {
		t.Fatalf("zero-responder variable cost = %d, want telecom-only %d", zeroResp.VariableCostUGX, wantTelecom)
	}
	if _, err := EvaluateUnitCosts([]IncidentCostInput{{Category: "other", RespondersAttended: -1, T1: t1}}, rates, 0, 0); err == nil {
		t.Fatal("negative RespondersAttended accepted")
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
		{Category: "acute_medical", AgeBand: "newborn", Severity: incident.SevRed, DestinationFacility: "hc_1",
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
		t.Fatalf("claims = %+v, want 2 (obstetric + newborn at OU_HC1)", pack.Claims)
	}
	if pack.Claims[0].FacilityOrgUnit != "OU_HC1" || pack.Claims[0].FacilityMFLCode != "MFL-001" {
		t.Fatalf("claim[0] = %+v", pack.Claims[0])
	}
}
