package reporting

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/location"
)

// Transport modes tracked against MoH SP II Annex I SI 3.11.
const (
	TransportAmbulance = "ambulance"
	TransportCommunity = "community_transporter"
	TransportOther     = "other"
	TransportUnknown   = "unknown"
)

// MPDSR outcome codes (closed vocabulary, non-PII).
const (
	OutcomeMaternalDeath = "maternal_death"
	OutcomeStillbirth    = "stillbirth"
	OutcomeNeonatalDeath = "neonatal_death"
	OutcomeOtherDeath    = "other_death"
)

// DefaultMinCellSize applies small-cell disclosure control (R15) to rare
// counts such as maternal and perinatal deaths.
const DefaultMinCellSize = 5

// MoH SP II Annex I SI 3.11 reference benchmarks (2025/26-2029/30).
const (
	MoHAmbulanceArrivalBaselinePct = 7.4
	MoHAmbulanceArrivalTargetPct   = 27.0
)

// IncidentRecord is the non-PII aggregate input row for one incident.
type IncidentRecord struct {
	State               incident.State
	Severity            incident.Severity
	Category            string
	AgeBand             string
	Ward                string
	DestinationFacility string
	TransportMode       string
	T1                  time.Time
	T2, T3, T4          *time.Time
	T5, T6, T7          *time.Time
	Escalated           bool
	Flags               []string
	AbsorbedCount       int
	RespondersAttended  int
	OutcomeKind         string
	ArrivalGrade        string
}

// ControlEvent is one dispatch suspension or stopping-rule event.
type ControlEvent struct {
	Action string
	At     time.Time
}

// Options configures report generation.
type Options struct {
	FY          FY
	Quarter     int // 0 = full FY, 1..4 = Uganda FY quarter
	MinCellSize int // default DefaultMinCellSize (5)
}

// CellValue holds a disclosure-controlled count. When Suppressed is true
// (1 <= raw < MinCellSize), Count is nil so JSON marshalling never leaks it.
type CellValue struct {
	Count      *int   `json:"count,omitempty"`
	Display    string `json:"display"`
	Suppressed bool   `json:"suppressed"`
}

func newCell(raw, minCell int) CellValue {
	if raw > 0 && raw < minCell {
		return CellValue{Display: fmt.Sprintf("<%d", minCell), Suppressed: true}
	}
	v := raw
	return CellValue{Count: &v, Display: fmt.Sprintf("%d", raw), Suppressed: false}
}

// IntervalStats summarizes one T-to-T pre-hospital interval in seconds.
type IntervalStats struct {
	Count         int     `json:"count"`
	MedianSeconds float64 `json:"median_seconds"`
	P90Seconds    float64 `json:"p90_seconds"`
}

// IntervalSummary groups all MoH pre-hospital time intervals.
type IntervalSummary struct {
	CallToDispatch  IntervalStats `json:"call_to_dispatch_t1_t2"`
	DispatchToAlert IntervalStats `json:"dispatch_to_alert_t2_t3"`
	DispatchToAcpt  IntervalStats `json:"dispatch_to_accept_t2_t4"`
	DispatchToScene IntervalStats `json:"dispatch_to_scene_t2_t5"`
	SceneCare       IntervalStats `json:"scene_care_t5_t6"`
	SceneToFacility IntervalStats `json:"scene_to_facility_t6_t7"`
	CallToFacility  IntervalStats `json:"call_to_facility_t1_t7"`
}

// CaseloadSummary holds non-merged incident counts.
type CaseloadSummary struct {
	Total      int            `json:"total"`
	BySeverity map[string]int `json:"by_severity"`
	ByCategory map[string]int `json:"by_category"`
	ByAgeBand  map[string]int `json:"by_age_band"`
	ByWard     map[string]int `json:"by_ward"`
}

// EMSSummary reports MoH SP II SI 3.11 EMS indicators.
type EMSSummary struct {
	ByTransportMode        map[string]int `json:"by_transport_mode"`
	KnownTransportTotal    int            `json:"known_transport_total"`
	AmbulanceArrivalPct    float64        `json:"ambulance_arrival_pct"`
	MoHBaselinePct         float64        `json:"moh_sp2_baseline_pct"`
	MoHTarget2030Pct       float64        `json:"moh_sp2_target_2030_pct"`
	ArrivedOnSceneCount    int            `json:"arrived_on_scene_count"`
	ReachedFacilityCount   int            `json:"reached_facility_count"`
	EscalatedIncidentCount int            `json:"escalated_incident_count"`
}

// MPDSRBreakdown holds disclosure-controlled maternal and perinatal death counts.
type MPDSRBreakdown struct {
	OrgUnit        string    `json:"org_unit"`
	MaternalDeaths CellValue `json:"maternal_deaths"`
	Stillbirths    CellValue `json:"stillbirths"`
	NeonatalDeaths CellValue `json:"neonatal_deaths"`
}

// MPDSRSummary reports aggregate maternal and perinatal surveillance totals.
type MPDSRSummary struct {
	ObstetricIncidents int              `json:"obstetric_incidents"`
	NewbornIncidents   int              `json:"newborn_incidents"`
	Under5Incidents    int              `json:"under_5_incidents"`
	MaternalDeaths     CellValue        `json:"maternal_deaths"`
	Stillbirths        CellValue        `json:"stillbirths"`
	NeonatalDeaths     CellValue        `json:"neonatal_deaths"`
	ByWard             []MPDSRBreakdown `json:"by_ward"`
	ByFacility         []MPDSRBreakdown `json:"by_facility"`
}

// HNAPSummary tracks multi-caller disasters, outbreaks and dispatch stress
// aligned to MoH's Climate Change Health National Adaptation Plan (2025-2030).
type HNAPSummary struct {
	MergedDuplicateCalls int `json:"merged_duplicate_calls"`
	MultiCallerIncidents int `json:"multi_caller_incidents"`
	OutbreakFlagged      int `json:"outbreak_flagged"`
	DispatchSuspensions  int `json:"dispatch_suspensions"`
	StoppingRuleBreaches int `json:"stopping_rule_breaches"`
}

// Report is the complete MoH SP II aggregate report for one reporting window.
type Report struct {
	FiscalYear           string          `json:"fiscal_year"`
	Quarter              int             `json:"quarter"`
	DHIS2Period          string          `json:"dhis2_period"`
	WindowStartUTC       time.Time       `json:"window_start_utc"`
	WindowEndUTC         time.Time       `json:"window_end_utc"`
	AnnualReportDeadline string          `json:"annual_report_deadline"`
	MinCellSize          int             `json:"min_cell_size"`
	ObservedOnly         bool            `json:"observed_only"`
	Disclaimer           string          `json:"disclaimer"`
	Caseload             CaseloadSummary `json:"caseload"`
	Intervals            IntervalSummary `json:"intervals"`
	EMS                  EMSSummary      `json:"ems"`
	MPDSR                MPDSRSummary    `json:"mpdsr"`
	HNAP                 HNAPSummary     `json:"hnap"`
	wardOrgUnit          map[string]string
}

// Build aggregates records and control events within the configured Uganda FY
// window into an observed-only, disclosure-controlled MoH SP II report.
func Build(records []IncidentRecord, controls []ControlEvent, gaz location.File, opt Options) (Report, error) {
	from, to, err := opt.FY.Window(opt.Quarter)
	if err != nil {
		return Report{}, err
	}
	minCell := opt.MinCellSize
	if minCell == 0 {
		minCell = DefaultMinCellSize
	}
	if minCell < DefaultMinCellSize {
		return Report{}, fmt.Errorf("reporting: min_cell_size %d must be at least %d", minCell, DefaultMinCellSize)
	}
	wardOU := make(map[string]string, len(gaz.Wards))
	for _, w := range gaz.Wards {
		if w.DHIS2OrgUnitID != "" {
			wardOU[w.ID] = w.DHIS2OrgUnitID
		} else {
			wardOU[w.ID] = w.ID
		}
	}
	facOU := make(map[string]string, len(gaz.Facilities))
	for _, f := range gaz.Facilities {
		switch {
		case f.DHIS2OrgUnitID != "":
			facOU[f.ID] = f.DHIS2OrgUnitID
		case f.MFLCode != "":
			facOU[f.ID] = f.MFLCode
		default:
			facOU[f.ID] = f.ID
		}
	}

	rep := Report{
		FiscalYear:           opt.FY.String(),
		Quarter:              opt.Quarter,
		DHIS2Period:          opt.FY.DHIS2Period(opt.Quarter),
		WindowStartUTC:       from,
		WindowEndUTC:         to,
		AnnualReportDeadline: opt.FY.AnnualReportDeadline().Format("2006-01-02"),
		MinCellSize:          minCell,
		ObservedOnly:         true,
		Disclaimer:           "Observed operational counts and server timestamps only; no modelled health impact (Model Card §6).",
		Caseload: CaseloadSummary{
			BySeverity: map[string]int{},
			ByCategory: map[string]int{},
			ByAgeBand:  map[string]int{},
			ByWard:     map[string]int{},
		},
		EMS: EMSSummary{
			ByTransportMode:  map[string]int{},
			MoHBaselinePct:   MoHAmbulanceArrivalBaselinePct,
			MoHTarget2030Pct: MoHAmbulanceArrivalTargetPct,
		},
		wardOrgUnit: wardOU,
	}

	var d12, d23, d24, d25, d56, d67, d17 []float64
	var matTotal, sbTotal, neoTotal int
	byWard := map[string]*mpCounts{}
	byFac := map[string]*mpCounts{}
	bump := func(m map[string]*mpCounts, key string, outcome string) {
		if key == "" {
			return
		}
		c := m[key]
		if c == nil {
			c = &mpCounts{}
			m[key] = c
		}
		switch outcome {
		case OutcomeMaternalDeath:
			c.mat++
		case OutcomeStillbirth:
			c.sb++
		case OutcomeNeonatalDeath:
			c.neo++
		}
	}

	for _, r := range records {
		if r.State == incident.StateMerged {
			continue
		}
		if r.T1.Before(from) || !r.T1.Before(to) {
			continue
		}
		rep.Caseload.Total++
		sev := string(r.Severity)
		if sev == "" {
			sev = "unclassified"
		}
		rep.Caseload.BySeverity[sev]++
		if r.Category != "" {
			rep.Caseload.ByCategory[r.Category]++
		}
		if r.AgeBand != "" {
			rep.Caseload.ByAgeBand[r.AgeBand]++
		}
		if r.Ward != "" {
			rep.Caseload.ByWard[r.Ward]++
		}

		if r.Category == "obstetric" {
			rep.MPDSR.ObstetricIncidents++
		}
		switch r.AgeBand {
		case "newborn":
			rep.MPDSR.NewbornIncidents++
			rep.MPDSR.Under5Incidents++
		case "under_5":
			rep.MPDSR.Under5Incidents++
		}

		mode := r.TransportMode
		if mode == "" {
			mode = TransportUnknown
		}
		rep.EMS.ByTransportMode[mode]++
		if mode != TransportUnknown {
			rep.EMS.KnownTransportTotal++
		}
		if r.T5 != nil {
			rep.EMS.ArrivedOnSceneCount++
		}
		if r.T7 != nil {
			rep.EMS.ReachedFacilityCount++
		}
		if r.Escalated {
			rep.EMS.EscalatedIncidentCount++
		}

		appendDiff(&d12, &r.T1, r.T2)
		appendDiff(&d23, r.T2, r.T3)
		appendDiff(&d24, r.T2, r.T4)
		appendDiff(&d25, r.T2, r.T5)
		appendDiff(&d56, r.T5, r.T6)
		appendDiff(&d67, r.T6, r.T7)
		appendDiff(&d17, &r.T1, r.T7)

		switch r.OutcomeKind {
		case OutcomeMaternalDeath:
			matTotal++
		case OutcomeStillbirth:
			sbTotal++
		case OutcomeNeonatalDeath:
			neoTotal++
		}
		if r.OutcomeKind == OutcomeMaternalDeath || r.OutcomeKind == OutcomeStillbirth || r.OutcomeKind == OutcomeNeonatalDeath {
			wKey := wardOU[r.Ward]
			if wKey == "" {
				wKey = r.Ward
			}
			bump(byWard, wKey, r.OutcomeKind)
			fKey := facOU[r.DestinationFacility]
			if fKey == "" {
				fKey = r.DestinationFacility
			}
			bump(byFac, fKey, r.OutcomeKind)
		}

		if r.AbsorbedCount > 0 {
			rep.HNAP.MergedDuplicateCalls += r.AbsorbedCount
			rep.HNAP.MultiCallerIncidents++
		}
		for _, fl := range r.Flags {
			if strings.Contains(fl, "outbreak") {
				rep.HNAP.OutbreakFlagged++
				break
			}
		}
	}

	for _, ce := range controls {
		if ce.At.Before(from) || !ce.At.Before(to) {
			continue
		}
		switch ce.Action {
		case "suspended":
			rep.HNAP.DispatchSuspensions++
		case "stopping_rule_breached":
			rep.HNAP.StoppingRuleBreaches++
		}
	}

	if rep.EMS.KnownTransportTotal > 0 {
		pct := float64(rep.EMS.ByTransportMode[TransportAmbulance]) * 100.0 / float64(rep.EMS.KnownTransportTotal)
		rep.EMS.AmbulanceArrivalPct = math.Round(pct*100) / 100
	}

	rep.Intervals = IntervalSummary{
		CallToDispatch:  summarize(d12),
		DispatchToAlert: summarize(d23),
		DispatchToAcpt:  summarize(d24),
		DispatchToScene: summarize(d25),
		SceneCare:       summarize(d56),
		SceneToFacility: summarize(d67),
		CallToFacility:  summarize(d17),
	}

	rep.MPDSR.MaternalDeaths = newCell(matTotal, minCell)
	rep.MPDSR.Stillbirths = newCell(sbTotal, minCell)
	rep.MPDSR.NeonatalDeaths = newCell(neoTotal, minCell)
	rep.MPDSR.ByWard = sortedMPDSR(byWard, minCell, rep.MPDSR.MaternalDeaths, rep.MPDSR.Stillbirths, rep.MPDSR.NeonatalDeaths)
	rep.MPDSR.ByFacility = sortedMPDSR(byFac, minCell, rep.MPDSR.MaternalDeaths, rep.MPDSR.Stillbirths, rep.MPDSR.NeonatalDeaths)

	return rep, nil
}

func appendDiff(dst *[]float64, a, b *time.Time) {
	if a == nil || b == nil {
		return
	}
	sec := b.Sub(*a).Seconds()
	if sec >= 0 {
		*dst = append(*dst, sec)
	}
}

func summarize(vals []float64) IntervalStats {
	n := len(vals)
	if n == 0 {
		return IntervalStats{}
	}
	s := slices.Clone(vals)
	slices.Sort(s)
	return IntervalStats{
		Count:         n,
		MedianSeconds: percentile(s, 0.50),
		P90Seconds:    percentile(s, 0.90),
	}
}

func percentile(sorted []float64, p float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	idx := int(math.Ceil(p*float64(n))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return math.Round(sorted[idx]*100) / 100
}

type mpCounts struct{ mat, sb, neo int }

func sortedMPDSR(m map[string]*mpCounts, minCell int, natMat, natSB, natNeo CellValue) []MPDSRBreakdown {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]MPDSRBreakdown, 0, len(keys))
	rawMat := make([]int, len(keys))
	rawSB := make([]int, len(keys))
	rawNeo := make([]int, len(keys))
	for i, k := range keys {
		c := m[k]
		rawMat[i], rawSB[i], rawNeo[i] = c.mat, c.sb, c.neo
		out = append(out, MPDSRBreakdown{
			OrgUnit:        k,
			MaternalDeaths: newCell(c.mat, minCell),
			Stillbirths:    newCell(c.sb, minCell),
			NeonatalDeaths: newCell(c.neo, minCell),
		})
	}
	applyComplementarySuppression(out, natMat, rawMat, func(b *MPDSRBreakdown) *CellValue { return &b.MaternalDeaths })
	applyComplementarySuppression(out, natSB, rawSB, func(b *MPDSRBreakdown) *CellValue { return &b.Stillbirths })
	applyComplementarySuppression(out, natNeo, rawNeo, func(b *MPDSRBreakdown) *CellValue { return &b.NeonatalDeaths })
	return out
}

func applyComplementarySuppression(rows []MPDSRBreakdown, total CellValue, raw []int, field func(*MPDSRBreakdown) *CellValue) {
	if total.Suppressed || total.Count == nil || *total.Count == 0 {
		return
	}
	suppressed := 0
	victim := -1
	victimVal := 0
	for i := range rows {
		cell := field(&rows[i])
		if cell.Suppressed {
			suppressed++
			continue
		}
		if raw[i] > 0 && (victim == -1 || raw[i] < victimVal) {
			victim = i
			victimVal = raw[i]
		}
	}
	if suppressed == 1 && victim != -1 {
		*field(&rows[victim]) = CellValue{Display: "suppressed", Suppressed: true}
	}
}
