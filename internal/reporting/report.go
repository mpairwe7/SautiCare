package reporting

import (
	"errors"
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
	WardOrgUnit         string
	DestinationFacility string
	FacilityOrgUnit     string
	FacilityMFLCode     string
	TransportMode       string
	T1                  time.Time
	T2, T3, T4          *time.Time
	T5, T6, T7          *time.Time
	Escalated           bool
	Flags               []string
	AbsorbedCount       int
	RespondersByRole    map[string]int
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
	FY               FY
	Quarter          int  // 0 = full FY, 1..4 = Uganda FY quarter
	MinCellSize      int  // default DefaultMinCellSize (5)
	OutcomesRecorded bool // true only when the input producer collects clinical outcomes
}

// CellValue holds a disclosure-controlled or unavailable count. When
// Suppressed is true or the count is unavailable, Count is nil so JSON
// marshalling never leaks a raw value.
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

func suppressedCell() CellValue {
	return CellValue{Display: "suppressed", Suppressed: true}
}

func unavailableCell() CellValue {
	return CellValue{Display: "unavailable", Suppressed: false}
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
	OutcomesAvailable  bool             `json:"outcomes_available"`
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
	caseloadByOrgUnit    map[string]int
}

// Build aggregates records and control events within the configured Uganda FY
// window into an observed-only, disclosure-controlled MoH SP II report.
// When records span the full FY, cross-period disclosure control coordinates
// quarterly and annual MPDSR releases so combining them cannot reconstruct
// suppressed counts.
func Build(records []IncidentRecord, controls []ControlEvent, gaz location.File, opt Options) (Report, error) {
	from, to, err := opt.FY.Window(opt.Quarter)
	if err != nil {
		return Report{}, err
	}
	fyFrom, fyTo, err := opt.FY.Window(0)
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

	resolveWard := func(r IncidentRecord) string {
		if r.WardOrgUnit != "" {
			return r.WardOrgUnit
		}
		if ou := wardOU[r.Ward]; ou != "" {
			return ou
		}
		return r.Ward
	}
	resolveFac := func(r IncidentRecord) string {
		if r.FacilityOrgUnit != "" {
			return r.FacilityOrgUnit
		}
		if ou := facOU[r.DestinationFacility]; ou != "" {
			return ou
		}
		return r.DestinationFacility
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
		caseloadByOrgUnit: map[string]int{},
	}

	var qStarts [5]time.Time
	for q := 1; q <= 4; q++ {
		qs, qe, qErr := opt.FY.Window(q)
		if qErr != nil {
			return Report{}, qErr
		}
		qStarts[q-1] = qs
		if q == 4 {
			qStarts[4] = qe
		}
	}
	quarterIndex := func(t time.Time) int {
		for q := range 4 {
			if !t.Before(qStarts[q]) && t.Before(qStarts[q+1]) {
				return q
			}
		}
		return -1
	}

	var d12, d23, d24, d25, d56, d67, d17 []float64
	var natByQ [4]mpCounts
	wardByQ := map[string]*[4]mpCounts{}
	facByQ := map[string]*[4]mpCounts{}
	ensureOU := func(m map[string]*[4]mpCounts, ou string) {
		if ou == "" {
			return
		}
		if m[ou] == nil {
			m[ou] = &[4]mpCounts{}
		}
	}
	if opt.OutcomesRecorded {
		for _, w := range gaz.Wards {
			ensureOU(wardByQ, wardOU[w.ID])
		}
		for _, f := range gaz.Facilities {
			ensureOU(facByQ, facOU[f.ID])
		}
	}

	for _, r := range records {
		if r.State == incident.StateMerged {
			continue
		}
		if r.OutcomeKind != "" && !opt.OutcomesRecorded {
			return Report{}, errors.New("reporting: outcome values present but OutcomesRecorded is false")
		}
		inFY := !r.T1.Before(fyFrom) && r.T1.Before(fyTo)
		if inFY && opt.OutcomesRecorded {
			wOU := resolveWard(r)
			fOU := resolveFac(r)
			ensureOU(wardByQ, wOU)
			ensureOU(facByQ, fOU)
			if qi := quarterIndex(r.T1); qi >= 0 {
				addOutcome(&natByQ[qi], r.OutcomeKind)
				if wOU != "" {
					addOutcome(&wardByQ[wOU][qi], r.OutcomeKind)
				}
				if fOU != "" {
					addOutcome(&facByQ[fOU][qi], r.OutcomeKind)
				}
			}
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
		if wOU := resolveWard(r); wOU != "" {
			rep.caseloadByOrgUnit[wOU]++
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

	if !opt.OutcomesRecorded {
		rep.MPDSR.OutcomesAvailable = false
		rep.MPDSR.MaternalDeaths = unavailableCell()
		rep.MPDSR.Stillbirths = unavailableCell()
		rep.MPDSR.NeonatalDeaths = unavailableCell()
		return rep, nil
	}

	rep.MPDSR.OutcomesAvailable = true
	buildMPDSR(&rep.MPDSR, natByQ, wardByQ, facByQ, opt.Quarter, minCell)
	return rep, nil
}

type mpCounts struct{ mat, sb, neo int }

func addOutcome(c *mpCounts, outcome string) {
	switch outcome {
	case OutcomeMaternalDeath:
		c.mat++
	case OutcomeStillbirth:
		c.sb++
	case OutcomeNeonatalDeath:
		c.neo++
	}
}

func buildMPDSR(dst *MPDSRSummary, natByQ [4]mpCounts, wardByQ, facByQ map[string]*[4]mpCounts, quarter, minCell int) {
	wardKeys := sortedKeys(wardByQ)
	facKeys := sortedKeys(facByQ)
	dst.ByWard = make([]MPDSRBreakdown, len(wardKeys))
	for i, k := range wardKeys {
		dst.ByWard[i].OrgUnit = k
	}
	dst.ByFacility = make([]MPDSRBreakdown, len(facKeys))
	for i, k := range facKeys {
		dst.ByFacility[i].OrgUnit = k
	}

	applyMetric := func(
		pick func(mpCounts) int,
		setNat func(CellValue),
		setRow func(*MPDSRBreakdown, CellValue),
	) {
		var natQ [4]int
		natAnn := 0
		for q := range 4 {
			natQ[q] = pick(natByQ[q])
			natAnn += natQ[q]
		}
		qCells, annCell := suppressVector(natQ[:], natAnn, minCell)
		var natCell CellValue
		var natRaw int
		if quarter == 0 {
			natCell = annCell
			natRaw = natAnn
		} else {
			natCell = qCells[quarter-1]
			natRaw = natQ[quarter-1]
		}

		wardCells, natCell := suppressBreakdown(wardKeys, wardByQ, pick, quarter, minCell, natRaw, natCell)
		facCells, natCell := suppressBreakdown(facKeys, facByQ, pick, quarter, minCell, natRaw, natCell)
		if natCell.Suppressed {
			guardSuppressedTotal(wardKeys, wardByQ, pick, quarter, wardCells)
			guardSuppressedTotal(facKeys, facByQ, pick, quarter, facCells)
		}

		setNat(natCell)
		for i := range wardKeys {
			setRow(&dst.ByWard[i], wardCells[i])
		}
		for i := range facKeys {
			setRow(&dst.ByFacility[i], facCells[i])
		}
	}

	applyMetric(
		func(c mpCounts) int { return c.mat },
		func(v CellValue) { dst.MaternalDeaths = v },
		func(b *MPDSRBreakdown, v CellValue) { b.MaternalDeaths = v },
	)
	applyMetric(
		func(c mpCounts) int { return c.sb },
		func(v CellValue) { dst.Stillbirths = v },
		func(b *MPDSRBreakdown, v CellValue) { b.Stillbirths = v },
	)
	applyMetric(
		func(c mpCounts) int { return c.neo },
		func(v CellValue) { dst.NeonatalDeaths = v },
		func(b *MPDSRBreakdown, v CellValue) { b.NeonatalDeaths = v },
	)
}

func suppressBreakdown(
	keys []string,
	byQ map[string]*[4]mpCounts,
	pick func(mpCounts) int,
	quarter, minCell, natRaw int,
	natCell CellValue,
) ([]CellValue, CellValue) {
	if len(keys) == 0 {
		return nil, natCell
	}
	raw := make([]int, len(keys))
	preSuppressed := make([]bool, len(keys))
	for i, k := range keys {
		qs := byQ[k]
		var qVals [4]int
		ann := 0
		for q := range 4 {
			qVals[q] = pick(qs[q])
			ann += qVals[q]
		}
		qCells, annCell := suppressVector(qVals[:], ann, minCell)
		if quarter == 0 {
			raw[i] = ann
			preSuppressed[i] = annCell.Suppressed
		} else {
			raw[i] = qVals[quarter-1]
			preSuppressed[i] = qCells[quarter-1].Suppressed
		}
	}
	cells, nextNat := suppressVectorWithSeeds(raw, preSuppressed, natRaw, natCell, minCell)
	return cells, nextNat
}

func guardSuppressedTotal(keys []string, byQ map[string]*[4]mpCounts, pick func(mpCounts) int, quarter int, cells []CellValue) {
	if len(keys) == 0 {
		return
	}
	nonZeroVisible := -1
	nonZeroMin := 0
	for i, k := range keys {
		if cells[i].Suppressed {
			return
		}
		qs := byQ[k]
		v := 0
		if quarter == 0 {
			for q := range 4 {
				v += pick(qs[q])
			}
		} else {
			v = pick(qs[quarter-1])
		}
		if v > 0 && (nonZeroVisible == -1 || v < nonZeroMin) {
			nonZeroVisible = i
			nonZeroMin = v
		}
	}
	if nonZeroVisible != -1 {
		cells[nonZeroVisible] = suppressedCell()
	}
}

func suppressVector(raw []int, total, minCell int) ([]CellValue, CellValue) {
	return suppressVectorWithSeeds(raw, nil, total, newCell(total, minCell), minCell)
}

func suppressVectorWithSeeds(raw []int, seeds []bool, total int, totalCell CellValue, minCell int) ([]CellValue, CellValue) {
	n := len(raw)
	sup := make([]bool, n)
	nSup := 0
	for i, v := range raw {
		if (v > 0 && v < minCell) || (i < len(seeds) && seeds[i]) {
			sup[i] = true
			nSup++
		}
	}
	if nSup == 0 {
		out := make([]CellValue, n)
		for i, v := range raw {
			out[i] = newCell(v, minCell)
		}
		return out, totalCell
	}
	if nSup == 1 && n >= 2 {
		if peer := pickSuppressionPeer(raw, sup); peer != -1 {
			sup[peer] = true
			nSup++
		}
	}
	if !totalCell.Suppressed {
		for {
			visSum := 0
			vMin := 0
			for i, v := range raw {
				if sup[i] {
					continue
				}
				visSum += v
				if v > 0 && (vMin == 0 || v < vMin) {
					vMin = v
				}
			}
			rem := total - visSum
			tight := nSup < 2 || rem <= nSup || (vMin > 0 && nSup == 2 && rem >= vMin+minCell-1)
			if !tight {
				break
			}
			peer := pickSuppressionPeer(raw, sup)
			if peer == -1 {
				totalCell = suppressedCell()
				break
			}
			sup[peer] = true
			nSup++
		}
	}
	out := make([]CellValue, n)
	for i, v := range raw {
		if sup[i] {
			out[i] = suppressedCell()
		} else {
			out[i] = newCell(v, minCell)
		}
	}
	return out, totalCell
}

func pickSuppressionPeer(raw []int, sup []bool) int {
	bestNZ := -1
	bestNZVal := 0
	firstZero := -1
	for i, v := range raw {
		if sup[i] {
			continue
		}
		if v > 0 {
			if bestNZ == -1 || v < bestNZVal {
				bestNZ = i
				bestNZVal = v
			}
		} else if firstZero == -1 {
			firstZero = i
		}
	}
	if bestNZ != -1 {
		return bestNZ
	}
	return firstZero
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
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
