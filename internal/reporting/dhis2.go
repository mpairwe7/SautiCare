package reporting

import (
	"encoding/csv"
	"fmt"
	"io"
	"slices"
	"strconv"
)

// WriteDHIS2CSV writes aggregate, disclosure-controlled rows in DHIS2's
// 6-column CSV data-value import format:
// dataElement,period,orgUnit,categoryOptionCombo,attributeOptionCombo,value.
// Columns 4 and 5 are left empty so DHIS2 applies the default option combos.
func (r Report) WriteDHIS2CSV(w io.Writer) error {
	cw := csv.NewWriter(w)
	if err := cw.Write([]string{
		"dataElement", "period", "orgUnit", "categoryOptionCombo", "attributeOptionCombo", "value",
	}); err != nil {
		return err
	}
	row := func(elem, orgUnit, val string) error {
		return cw.Write([]string{elem, r.DHIS2Period, orgUnit, "", "", val})
	}
	if err := row("SAUTI_EMS_INCIDENTS_TOTAL", "NATIONAL", strconv.Itoa(r.Caseload.Total)); err != nil {
		return err
	}
	if r.EMS.KnownTransportTotal > 0 {
		if err := row("SAUTI_EMS_AMBULANCE_ARRIVAL_PCT", "NATIONAL", fmt.Sprintf("%.2f", r.EMS.AmbulanceArrivalPct)); err != nil {
			return err
		}
	}
	if r.Intervals.CallToDispatch.Count > 0 {
		if err := row("SAUTI_EMS_T1_T2_MEDIAN_S", "NATIONAL", fmt.Sprintf("%.2f", r.Intervals.CallToDispatch.MedianSeconds)); err != nil {
			return err
		}
	}
	if r.Intervals.DispatchToScene.Count > 0 {
		if err := row("SAUTI_EMS_T2_T5_MEDIAN_S", "NATIONAL", fmt.Sprintf("%.2f", r.Intervals.DispatchToScene.MedianSeconds)); err != nil {
			return err
		}
	}
	if err := row("SAUTI_RMNCAH_OBSTETRIC_TOTAL", "NATIONAL", strconv.Itoa(r.MPDSR.ObstetricIncidents)); err != nil {
		return err
	}
	if err := row("SAUTI_RMNCAH_NEWBORN_TOTAL", "NATIONAL", strconv.Itoa(r.MPDSR.NewbornIncidents)); err != nil {
		return err
	}
	if r.MPDSR.OutcomesAvailable {
		if err := row("SAUTI_MPDSR_MATERNAL_DEATHS", "NATIONAL", r.MPDSR.MaternalDeaths.Display); err != nil {
			return err
		}
		if err := row("SAUTI_MPDSR_STILLBIRTHS", "NATIONAL", r.MPDSR.Stillbirths.Display); err != nil {
			return err
		}
		if err := row("SAUTI_MPDSR_NEONATAL_DEATHS", "NATIONAL", r.MPDSR.NeonatalDeaths.Display); err != nil {
			return err
		}
	}
	if err := row("SAUTI_HNAP_MERGED_CALLS", "NATIONAL", strconv.Itoa(r.HNAP.MergedDuplicateCalls)); err != nil {
		return err
	}
	if err := row("SAUTI_HNAP_OUTBREAK_FLAGGED", "NATIONAL", strconv.Itoa(r.HNAP.OutbreakFlagged)); err != nil {
		return err
	}

	orgUnits := make([]string, 0, len(r.caseloadByOrgUnit))
	for ou := range r.caseloadByOrgUnit {
		orgUnits = append(orgUnits, ou)
	}
	slices.Sort(orgUnits)
	for _, ou := range orgUnits {
		if err := row("SAUTI_EMS_INCIDENTS_TOTAL", ou, strconv.Itoa(r.caseloadByOrgUnit[ou])); err != nil {
			return err
		}
	}
	if r.MPDSR.OutcomesAvailable {
		writeMPDSR := func(list []MPDSRBreakdown) error {
			for _, b := range list {
				if err := row("SAUTI_MPDSR_MATERNAL_DEATHS", b.OrgUnit, b.MaternalDeaths.Display); err != nil {
					return err
				}
				if err := row("SAUTI_MPDSR_STILLBIRTHS", b.OrgUnit, b.Stillbirths.Display); err != nil {
					return err
				}
				if err := row("SAUTI_MPDSR_NEONATAL_DEATHS", b.OrgUnit, b.NeonatalDeaths.Display); err != nil {
					return err
				}
			}
			return nil
		}
		if err := writeMPDSR(r.MPDSR.ByWard); err != nil {
			return err
		}
		if err := writeMPDSR(r.MPDSR.ByFacility); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}
