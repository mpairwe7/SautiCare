package reporting

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/location"
)

func TestUgandaFiscalYearWindowsAndPeriods(t *testing.T) {
	fy, err := ParseFY("FY2026/27")
	if err != nil {
		t.Fatal(err)
	}
	from, to, err := fy.Window(0)
	if err != nil {
		t.Fatal(err)
	}
	wantFrom := time.Date(2026, 6, 30, 21, 0, 0, 0, time.UTC)
	wantTo := time.Date(2027, 6, 30, 21, 0, 0, 0, time.UTC)
	if !from.Equal(wantFrom) || !to.Equal(wantTo) {
		t.Fatalf("full FY window = [%v, %v), want [%v, %v)", from, to, wantFrom, wantTo)
	}
	if got := fy.DHIS2Period(0); got != "2026July" {
		t.Fatalf("full FY DHIS2 period = %q, want 2026July", got)
	}
	q1From, q1To, err := fy.Window(1)
	if err != nil {
		t.Fatal(err)
	}
	if !q1From.Equal(wantFrom) || !q1To.Equal(time.Date(2026, 9, 30, 21, 0, 0, 0, time.UTC)) {
		t.Fatalf("Q1 window = [%v, %v)", q1From, q1To)
	}
	if got := fy.DHIS2Period(1); got != "2026Q3" {
		t.Fatalf("Q1 DHIS2 period = %q, want 2026Q3", got)
	}
	if got := fy.DHIS2Period(3); got != "2027Q1" {
		t.Fatalf("Q3 DHIS2 period = %q, want 2027Q1", got)
	}
	if deadline := fy.AnnualReportDeadline(); deadline.Month() != time.August || deadline.Year() != 2027 {
		t.Fatalf("AnnualReportDeadline = %v, want August 2027", deadline)
	}
	for _, bad := range []string{"", "2026/27", "FY2026/28", "FY2026/26", "FYabcd/ef"} {
		if _, err := ParseFY(bad); err == nil {
			t.Errorf("ParseFY(%q) succeeded, want error", bad)
		}
	}
}

func TestBuildReportKPIsDisclosureControlAndDHIS2(t *testing.T) {
	fy, _ := ParseFY("FY2026/27")
	base := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)
	at := func(sec int) *time.Time {
		v := base.Add(time.Duration(sec) * time.Second)
		return &v
	}
	gaz := location.File{
		Version: "test-1",
		Status:  location.StatusPlaceholder,
		Wards: []location.Ward{
			{ID: "w01", DHIS2OrgUnitID: "OU_W01"},
			{ID: "w02", DHIS2OrgUnitID: "OU_W02"},
		},
		Facilities: []location.Facility{
			{ID: "hc_1", MFLCode: "MFL-001", DHIS2OrgUnitID: "OU_HC1"},
		},
	}

	var recs []IncidentRecord
	for i := range 5 {
		mode := TransportCommunity
		if i < 2 {
			mode = TransportAmbulance
		}
		outcome := ""
		if i == 0 {
			outcome = OutcomeMaternalDeath
		}
		recs = append(recs, IncidentRecord{
			State:               incident.StateClosed,
			Severity:            incident.SevRed,
			Category:            "obstetric",
			AgeBand:             "age_18_59",
			Ward:                "w01",
			DestinationFacility: "hc_1",
			TransportMode:       mode,
			T1:                  base.Add(time.Duration(i) * time.Minute),
			T2:                  at(i*60 + 30),
			T3:                  at(i*60 + 40),
			T4:                  at(i*60 + 90),
			T5:                  at(i*60 + 420),
			T6:                  at(i*60 + 600),
			T7:                  at(i*60 + 1200),
			OutcomeKind:         outcome,
		})
	}
	for i := range 6 {
		outcome := ""
		if i < 5 {
			outcome = OutcomeNeonatalDeath
		}
		var flags []string
		absorbed := 0
		if i == 0 {
			flags = []string{"outbreak_suspected"}
			absorbed = 2
		}
		recs = append(recs, IncidentRecord{
			State:               incident.StateClosed,
			Severity:            incident.SevRed,
			Category:            "acute_medical",
			AgeBand:             "newborn",
			Ward:                "w02",
			DestinationFacility: "hc_1",
			TransportMode:       TransportCommunity,
			T1:                  base.Add(time.Duration(10+i) * time.Minute),
			T2:                  at((10+i)*60 + 45),
			T5:                  at((10+i)*60 + 345),
			Flags:               flags,
			AbsorbedCount:       absorbed,
			OutcomeKind:         outcome,
		})
	}
	recs = append(recs,
		IncidentRecord{State: incident.StateMerged, Severity: incident.SevRed, Category: "trauma", Ward: "w01", T1: base},
		IncidentRecord{State: incident.StateClosed, Severity: incident.SevGreen, Category: "other", Ward: "w01", T1: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)},
	)
	controls := []ControlEvent{
		{Action: "stopping_rule_breached", At: base.Add(time.Hour)},
		{Action: "suspended", At: base.Add(time.Hour)},
	}

	if _, err := Build(recs, controls, gaz, Options{FY: fy, Quarter: 2, MinCellSize: 1}); err == nil {
		t.Fatal("MinCellSize below 5 accepted")
	}

	rep, err := Build(recs, controls, gaz, Options{FY: fy, Quarter: 2, MinCellSize: 5})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.ObservedOnly {
		t.Fatal("ObservedOnly must always be true (Model Card §6)")
	}
	if rep.Caseload.Total != 11 {
		t.Fatalf("Total = %d, want 11 (merged and out-of-window excluded)", rep.Caseload.Total)
	}
	if rep.Caseload.ByAgeBand["newborn"] != 6 || rep.Caseload.ByCategory["obstetric"] != 5 {
		t.Fatalf("caseload breakdown = %+v", rep.Caseload)
	}
	if rep.EMS.ByTransportMode[TransportAmbulance] != 2 || rep.EMS.ByTransportMode[TransportCommunity] != 9 {
		t.Fatalf("transport modes = %+v", rep.EMS.ByTransportMode)
	}
	if rep.EMS.AmbulanceArrivalPct < 18.1 || rep.EMS.AmbulanceArrivalPct > 18.2 {
		t.Fatalf("AmbulanceArrivalPct = %.2f, want ~18.18", rep.EMS.AmbulanceArrivalPct)
	}
	if rep.Intervals.CallToDispatch.Count != 11 || rep.Intervals.CallToDispatch.MedianSeconds != 45 {
		t.Fatalf("CallToDispatch = %+v", rep.Intervals.CallToDispatch)
	}
	if !rep.MPDSR.MaternalDeaths.Suppressed || rep.MPDSR.MaternalDeaths.Display != "<5" {
		t.Fatalf("MaternalDeaths = %+v, want suppressed <5", rep.MPDSR.MaternalDeaths)
	}
	if rep.MPDSR.NeonatalDeaths.Suppressed || rep.MPDSR.NeonatalDeaths.Display != "5" {
		t.Fatalf("NeonatalDeaths = %+v, want visible 5", rep.MPDSR.NeonatalDeaths)
	}
	rawJSON, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		MPDSR struct {
			MaternalDeaths map[string]any `json:"maternal_deaths"`
			ByWard         []struct {
				OrgUnit        string         `json:"org_unit"`
				MaternalDeaths map[string]any `json:"maternal_deaths"`
			} `json:"by_ward"`
		} `json:"mpdsr"`
	}
	if err := json.Unmarshal(rawJSON, &decoded); err != nil {
		t.Fatal(err)
	}
	if _, leaked := decoded.MPDSR.MaternalDeaths["count"]; leaked {
		t.Fatalf("suppressed maternal death raw count leaked into JSON: %+v", decoded.MPDSR.MaternalDeaths)
	}
	if _, leaked := decoded.MPDSR.ByWard[0].MaternalDeaths["count"]; leaked {
		t.Fatalf("suppressed ward maternal death raw count leaked into JSON: %+v", decoded.MPDSR.ByWard[0].MaternalDeaths)
	}
	if rep.HNAP.MergedDuplicateCalls != 2 || rep.HNAP.MultiCallerIncidents != 1 || rep.HNAP.OutbreakFlagged != 1 || rep.HNAP.StoppingRuleBreaches != 1 {
		t.Fatalf("HNAP = %+v", rep.HNAP)
	}
	var csvBuf bytes.Buffer
	if err := rep.WriteDHIS2CSV(&csvBuf); err != nil {
		t.Fatal(err)
	}
	csv := csvBuf.String()
	for _, want := range []string{
		"dataElement,period,orgUnit,value",
		",2026Q4,OU_W01,",
		",2026Q4,OU_W02,",
		"SAUTI_MPDSR_MATERNAL_DEATHS,2026Q4,NATIONAL,<5",
		"SAUTI_MPDSR_NEONATAL_DEATHS,2026Q4,NATIONAL,5",
		"SAUTI_MPDSR_STILLBIRTHS,2026Q4,OU_W01,0",
		"SAUTI_MPDSR_MATERNAL_DEATHS,2026Q4,OU_HC1,<5",
		"SAUTI_MPDSR_NEONATAL_DEATHS,2026Q4,OU_HC1,5",
	} {
		if !strings.Contains(csv, want) {
			t.Errorf("DHIS2 CSV missing %q:\n%s", want, csv)
		}
	}
}

func TestComplementarySuppressionAndDHIS2EdgeCases(t *testing.T) {
	fy, _ := ParseFY("FY2026/27")
	base := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)
	gaz := location.File{
		Version: "test-2",
		Status:  location.StatusPlaceholder,
		Wards: []location.Ward{
			{ID: "w01", DHIS2OrgUnitID: "OU_SHARED"},
			{ID: "w02", DHIS2OrgUnitID: "OU_SHARED"},
			{ID: "w03", DHIS2OrgUnitID: "OU_W03"},
		},
	}

	var recs []IncidentRecord
	for range 5 {
		recs = append(recs, IncidentRecord{
			State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric",
			Ward: "w01", T1: base, OutcomeKind: OutcomeMaternalDeath,
		})
	}
	recs = append(recs,
		IncidentRecord{
			State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric",
			Ward: "w02", T1: base,
		},
		IncidentRecord{
			State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric",
			Ward: "w03", T1: base, OutcomeKind: OutcomeMaternalDeath,
		},
	)

	rep, err := Build(recs, nil, gaz, Options{FY: fy, Quarter: 2})
	if err != nil {
		t.Fatal(err)
	}
	if rep.MPDSR.MaternalDeaths.Suppressed || rep.MPDSR.MaternalDeaths.Display != "6" {
		t.Fatalf("national maternal deaths = %+v, want visible 6", rep.MPDSR.MaternalDeaths)
	}
	if len(rep.MPDSR.ByWard) != 2 {
		t.Fatalf("ByWard = %+v, want 2 org units", rep.MPDSR.ByWard)
	}
	for _, b := range rep.MPDSR.ByWard {
		if !b.MaternalDeaths.Suppressed || b.MaternalDeaths.Count != nil {
			t.Fatalf("complementary suppression failed for %s: %+v", b.OrgUnit, b.MaternalDeaths)
		}
	}

	var csvBuf bytes.Buffer
	if err := rep.WriteDHIS2CSV(&csvBuf); err != nil {
		t.Fatal(err)
	}
	csv := csvBuf.String()
	for _, absent := range []string{"SAUTI_EMS_AMBULANCE_ARRIVAL_PCT", "SAUTI_EMS_T1_T2_MEDIAN_S", "SAUTI_EMS_T2_T5_MEDIAN_S"} {
		if strings.Contains(csv, absent) {
			t.Errorf("DHIS2 CSV emitted %q with N=0:\n%s", absent, csv)
		}
	}
	if strings.Count(csv, "SAUTI_EMS_INCIDENTS_TOTAL,2026Q4,OU_SHARED,") != 1 ||
		!strings.Contains(csv, "SAUTI_EMS_INCIDENTS_TOTAL,2026Q4,OU_SHARED,6") {
		t.Errorf("shared ward orgUnit not aggregated cleanly:\n%s", csv)
	}
	if !strings.Contains(csv, "SAUTI_MPDSR_MATERNAL_DEATHS,2026Q4,OU_SHARED,suppressed") ||
		!strings.Contains(csv, "SAUTI_MPDSR_MATERNAL_DEATHS,2026Q4,OU_W03,<5") {
		t.Errorf("DHIS2 CSV missing complementary suppression rows:\n%s", csv)
	}
}
