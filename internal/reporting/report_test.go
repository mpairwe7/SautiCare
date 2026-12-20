package reporting

import (
	"bytes"
	"encoding/json"
	"slices"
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

	if _, err := Build(recs, controls, gaz, Options{FY: fy, Quarter: 2, MinCellSize: 1, OutcomesRecorded: true}); err == nil {
		t.Fatal("MinCellSize below 5 accepted")
	}
	if _, err := Build(recs, controls, gaz, Options{FY: fy, Quarter: 2, OutcomesRecorded: false}); err == nil {
		t.Fatal("non-empty outcomes accepted when OutcomesRecorded is false")
	}

	rep, err := Build(recs, controls, gaz, Options{FY: fy, Quarter: 2, MinCellSize: 5, OutcomesRecorded: true})
	if err != nil {
		t.Fatal(err)
	}
	if !rep.ObservedOnly || !rep.MPDSR.OutcomesAvailable {
		t.Fatalf("ObservedOnly=%v OutcomesAvailable=%v", rep.ObservedOnly, rep.MPDSR.OutcomesAvailable)
	}
	if rep.Caseload.Total != 11 {
		t.Fatalf("Total = %d, want 11", rep.Caseload.Total)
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
	if !rep.MPDSR.MaternalDeaths.Suppressed || rep.MPDSR.MaternalDeaths.Count != nil {
		t.Fatalf("MaternalDeaths = %+v, want suppressed with nil count", rep.MPDSR.MaternalDeaths)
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
	for _, bw := range decoded.MPDSR.ByWard {
		if _, leaked := bw.MaternalDeaths["count"]; leaked {
			t.Fatalf("suppressed ward maternal death raw count leaked into JSON: %+v", bw)
		}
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
		"dataElement,period,orgUnit,categoryOptionCombo,attributeOptionCombo,value",
		"SAUTI_EMS_INCIDENTS_TOTAL,2026Q4,OU_W01,,,5",
		"SAUTI_EMS_INCIDENTS_TOTAL,2026Q4,OU_W02,,,6",
		"SAUTI_MPDSR_MATERNAL_DEATHS,2026Q4,NATIONAL,,,suppressed",
		"SAUTI_MPDSR_NEONATAL_DEATHS,2026Q4,NATIONAL,,,5",
		"SAUTI_MPDSR_STILLBIRTHS,2026Q4,OU_W01,,,0",
		"SAUTI_MPDSR_MATERNAL_DEATHS,2026Q4,OU_HC1,,,suppressed",
		"SAUTI_MPDSR_NEONATAL_DEATHS,2026Q4,OU_HC1,,,5",
	} {
		if !strings.Contains(csv, want) {
			t.Errorf("DHIS2 CSV missing %q:\n%s", want, csv)
		}
	}
}

func TestUnavailableOutcomesOmittedFromMPDSRAndDHIS2(t *testing.T) {
	fy, _ := ParseFY("FY2026/27")
	base := time.Date(2026, 10, 15, 10, 0, 0, 0, time.UTC)
	recs := []IncidentRecord{{
		State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric",
		Ward: "w01", WardOrgUnit: "OU_HIST_W01", T1: base,
	}}
	rep, err := Build(recs, nil, location.File{}, Options{FY: fy, Quarter: 2, OutcomesRecorded: false})
	if err != nil {
		t.Fatal(err)
	}
	if rep.MPDSR.OutcomesAvailable || rep.MPDSR.MaternalDeaths.Display != "unavailable" || rep.MPDSR.MaternalDeaths.Count != nil {
		t.Fatalf("unavailable MPDSR = %+v", rep.MPDSR)
	}
	if len(rep.MPDSR.ByWard) != 0 || len(rep.MPDSR.ByFacility) != 0 {
		t.Fatalf("unavailable MPDSR breakdowns not empty: %+v", rep.MPDSR)
	}
	var csvBuf bytes.Buffer
	if err := rep.WriteDHIS2CSV(&csvBuf); err != nil {
		t.Fatal(err)
	}
	csv := csvBuf.String()
	for _, absent := range []string{"SAUTI_MPDSR_MATERNAL_DEATHS", "SAUTI_MPDSR_STILLBIRTHS", "SAUTI_MPDSR_NEONATAL_DEATHS"} {
		if strings.Contains(csv, absent) {
			t.Errorf("unavailable outcomes emitted %q:\n%s", absent, csv)
		}
	}
	if !strings.Contains(csv, "SAUTI_EMS_INCIDENTS_TOTAL,2026Q4,OU_HIST_W01,,,1") {
		t.Errorf("historical WardOrgUnit not preserved in DHIS2 CSV:\n%s", csv)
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

	var recs51 []IncidentRecord
	for range 5 {
		recs51 = append(recs51, IncidentRecord{
			State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric",
			Ward: "w01", T1: base, OutcomeKind: OutcomeMaternalDeath,
		})
	}
	recs51 = append(recs51,
		IncidentRecord{State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric", Ward: "w02", T1: base},
		IncidentRecord{State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric", Ward: "w03", T1: base, OutcomeKind: OutcomeMaternalDeath},
	)

	rep51, err := Build(recs51, nil, gaz, Options{FY: fy, Quarter: 2, OutcomesRecorded: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep51.MPDSR.MaternalDeaths.Suppressed || rep51.MPDSR.MaternalDeaths.Display != "6" {
		t.Fatalf("[5,1] national = %+v, want visible 6", rep51.MPDSR.MaternalDeaths)
	}
	for _, b := range rep51.MPDSR.ByWard {
		if !b.MaternalDeaths.Suppressed || b.MaternalDeaths.Count != nil || b.MaternalDeaths.Display != "suppressed" {
			t.Fatalf("[5,1] uniform suppression failed for %s: %+v", b.OrgUnit, b.MaternalDeaths)
		}
	}

	var recs44 []IncidentRecord
	for range 4 {
		recs44 = append(recs44,
			IncidentRecord{State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric", Ward: "w01", T1: base, OutcomeKind: OutcomeMaternalDeath},
			IncidentRecord{State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric", Ward: "w03", T1: base, OutcomeKind: OutcomeMaternalDeath},
		)
	}
	rep44, err := Build(recs44, nil, gaz, Options{FY: fy, Quarter: 2, OutcomesRecorded: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range rep44.MPDSR.ByWard {
		if !b.MaternalDeaths.Suppressed || b.MaternalDeaths.Display != "suppressed" {
			t.Fatalf("[4,4] uniform suppression failed for %s: %+v", b.OrgUnit, b.MaternalDeaths)
		}
	}

	fiveWardGaz := location.File{
		Version: "test-5w",
		Status:  location.StatusPlaceholder,
		Wards: []location.Ward{
			{ID: "w1", DHIS2OrgUnitID: "OU_1"},
			{ID: "w2", DHIS2OrgUnitID: "OU_2"},
			{ID: "w3", DHIS2OrgUnitID: "OU_3"},
			{ID: "w4", DHIS2OrgUnitID: "OU_4"},
			{ID: "w5", DHIS2OrgUnitID: "OU_5"},
		},
	}
	var recs11111 []IncidentRecord
	for _, w := range fiveWardGaz.Wards {
		recs11111 = append(recs11111, IncidentRecord{
			State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric",
			Ward: w.ID, T1: base, OutcomeKind: OutcomeMaternalDeath,
		})
	}
	rep11111, err := Build(recs11111, nil, fiveWardGaz, Options{FY: fy, Quarter: 2, OutcomesRecorded: true})
	if err != nil {
		t.Fatal(err)
	}
	if !rep11111.MPDSR.MaternalDeaths.Suppressed || rep11111.MPDSR.MaternalDeaths.Count != nil {
		t.Fatalf("[1,1,1,1,1] must suppress national total too, got %+v", rep11111.MPDSR.MaternalDeaths)
	}

	var csvBuf bytes.Buffer
	if err := rep51.WriteDHIS2CSV(&csvBuf); err != nil {
		t.Fatal(err)
	}
	csv := csvBuf.String()
	for _, absent := range []string{"SAUTI_EMS_AMBULANCE_ARRIVAL_PCT", "SAUTI_EMS_T1_T2_MEDIAN_S", "SAUTI_EMS_T2_T5_MEDIAN_S"} {
		if strings.Contains(csv, absent) {
			t.Errorf("DHIS2 CSV emitted %q with N=0:\n%s", absent, csv)
		}
	}
	if strings.Count(csv, "SAUTI_EMS_INCIDENTS_TOTAL,2026Q4,OU_SHARED,,,") != 1 ||
		!strings.Contains(csv, "SAUTI_EMS_INCIDENTS_TOTAL,2026Q4,OU_SHARED,,,6") {
		t.Errorf("shared ward orgUnit not aggregated cleanly:\n%s", csv)
	}
	if !strings.Contains(csv, "SAUTI_MPDSR_MATERNAL_DEATHS,2026Q4,OU_SHARED,,,suppressed") ||
		!strings.Contains(csv, "SAUTI_MPDSR_MATERNAL_DEATHS,2026Q4,OU_W03,,,suppressed") {
		t.Errorf("DHIS2 CSV missing uniform suppression rows:\n%s", csv)
	}
}

func TestMPDSRRowMembershipIndependentOfOutcomesAndCrossPeriodProtected(t *testing.T) {
	fy, _ := ParseFY("FY2026/27")
	gaz := location.File{
		Version: "test-row",
		Status:  location.StatusPlaceholder,
		Wards: []location.Ward{
			{ID: "w01", DHIS2OrgUnitID: "OU_W01"},
			{ID: "w02", DHIS2OrgUnitID: "OU_W02"},
		},
		Facilities: []location.Facility{
			{ID: "hc_1", DHIS2OrgUnitID: "OU_HC1"},
			{ID: "hc_2", DHIS2OrgUnitID: "OU_HC2"},
		},
	}
	q1 := time.Date(2026, 8, 10, 10, 0, 0, 0, time.UTC)
	q2 := time.Date(2026, 11, 10, 10, 0, 0, 0, time.UTC)
	q3 := time.Date(2027, 2, 10, 10, 0, 0, 0, time.UTC)
	q4 := time.Date(2027, 5, 10, 10, 0, 0, 0, time.UTC)

	noDeath, err := Build([]IncidentRecord{
		{State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric", Ward: "w01", DestinationFacility: "hc_1", T1: q2},
	}, nil, gaz, Options{FY: fy, Quarter: 2, OutcomesRecorded: true})
	if err != nil {
		t.Fatal(err)
	}
	oneDeath, err := Build([]IncidentRecord{
		{State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric", Ward: "w01", DestinationFacility: "hc_1", T1: q2, OutcomeKind: OutcomeMaternalDeath},
	}, nil, gaz, Options{FY: fy, Quarter: 2, OutcomesRecorded: true})
	if err != nil {
		t.Fatal(err)
	}
	rowKeys := func(rows []MPDSRBreakdown) []string {
		out := make([]string, len(rows))
		for i, r := range rows {
			out[i] = r.OrgUnit
		}
		return out
	}
	if !slices.Equal(rowKeys(noDeath.MPDSR.ByWard), rowKeys(oneDeath.MPDSR.ByWard)) {
		t.Fatalf("ward row membership changed with outcome: %v vs %v", rowKeys(noDeath.MPDSR.ByWard), rowKeys(oneDeath.MPDSR.ByWard))
	}
	if !slices.Equal(rowKeys(noDeath.MPDSR.ByFacility), rowKeys(oneDeath.MPDSR.ByFacility)) {
		t.Fatalf("facility row membership changed with outcome: %v vs %v", rowKeys(noDeath.MPDSR.ByFacility), rowKeys(oneDeath.MPDSR.ByFacility))
	}

	var fyRecs []IncidentRecord
	addN := func(n int, at time.Time) {
		for range n {
			fyRecs = append(fyRecs, IncidentRecord{
				State: incident.StateClosed, Severity: incident.SevRed, Category: "obstetric",
				Ward: "w01", DestinationFacility: "hc_1", T1: at, OutcomeKind: OutcomeMaternalDeath,
			})
		}
	}
	addN(5, q1)
	addN(1, q2)
	addN(6, q3)
	addN(7, q4)

	repQ1, err := Build(fyRecs, nil, gaz, Options{FY: fy, Quarter: 1, OutcomesRecorded: true})
	if err != nil {
		t.Fatal(err)
	}
	repQ2, err := Build(fyRecs, nil, gaz, Options{FY: fy, Quarter: 2, OutcomesRecorded: true})
	if err != nil {
		t.Fatal(err)
	}
	repAnn, err := Build(fyRecs, nil, gaz, Options{FY: fy, Quarter: 0, OutcomesRecorded: true})
	if err != nil {
		t.Fatal(err)
	}
	if !repQ1.MPDSR.MaternalDeaths.Suppressed || !repQ2.MPDSR.MaternalDeaths.Suppressed {
		t.Fatalf("cross-period suppression failed: Q1=%+v Q2=%+v Annual=%+v",
			repQ1.MPDSR.MaternalDeaths, repQ2.MPDSR.MaternalDeaths, repAnn.MPDSR.MaternalDeaths)
	}
	if repAnn.MPDSR.MaternalDeaths.Display != "19" {
		t.Fatalf("Annual = %+v, want 19", repAnn.MPDSR.MaternalDeaths)
	}
}
