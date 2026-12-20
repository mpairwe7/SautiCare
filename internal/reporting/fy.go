// Package reporting produces aggregate, non-PII Ministry of Health Strategic
// Plan II (2025/26-2029/30) indicators aligned to Uganda's July-June fiscal
// year, DHIS2 org-unit identifiers and small-cell disclosure control (ADR-0046).
//
// Observed metrics only (Model Card §6): no modelled mortality or DALYs are
// computed or exported.
package reporting

import (
	"fmt"
	"regexp"
	"strconv"
	"time"
)

// UgandaEAT is East Africa Time (UTC+3), with no daylight-saving shifts.
var UgandaEAT = time.FixedZone("EAT", 3*3600)

// FY represents one Uganda financial year (July 1 to June 30, EAT), e.g. FY2026/27.
type FY struct {
	StartYear int
}

var fyPattern = regexp.MustCompile(`^FY([0-9]{4})/([0-9]{2})$`)

// ParseFY parses a Uganda financial year string such as "FY2026/27".
func ParseFY(s string) (FY, error) {
	m := fyPattern.FindStringSubmatch(s)
	if m == nil {
		return FY{}, fmt.Errorf("reporting: invalid fiscal year %q (want FY2026/27)", s)
	}
	start, err := strconv.Atoi(m[1])
	if err != nil {
		return FY{}, fmt.Errorf("reporting: fiscal year %q: %w", s, err)
	}
	endTwo, err := strconv.Atoi(m[2])
	if err != nil {
		return FY{}, fmt.Errorf("reporting: fiscal year %q: %w", s, err)
	}
	if (start+1)%100 != endTwo {
		return FY{}, fmt.Errorf("reporting: fiscal year %q must span consecutive years", s)
	}
	return FY{StartYear: start}, nil
}

// String formats FY as "FY2026/27".
func (f FY) String() string {
	return fmt.Sprintf("FY%04d/%02d", f.StartYear, (f.StartYear+1)%100)
}

// ParseQuarter parses "", "0", or "Q1"-"Q4" (0 = full financial year).
func ParseQuarter(s string) (int, error) {
	switch s {
	case "", "0":
		return 0, nil
	case "Q1", "q1", "1":
		return 1, nil
	case "Q2", "q2", "2":
		return 2, nil
	case "Q3", "q3", "3":
		return 3, nil
	case "Q4", "q4", "4":
		return 4, nil
	default:
		return 0, fmt.Errorf("reporting: invalid quarter %q (want Q1-Q4 or empty)", s)
	}
}

// Window returns the half-open UTC interval [from, to) covering the full FY
// (quarter == 0) or Uganda FY quarter 1-4 (Q1=Jul-Sep, Q2=Oct-Dec, Q3=Jan-Mar, Q4=Apr-Jun).
func (f FY) Window(quarter int) (time.Time, time.Time, error) {
	if f.StartYear < 2000 || f.StartYear > 2100 {
		return time.Time{}, time.Time{}, fmt.Errorf("reporting: out-of-range start year %d", f.StartYear)
	}
	switch quarter {
	case 0:
		from := time.Date(f.StartYear, time.July, 1, 0, 0, 0, 0, UgandaEAT).UTC()
		to := time.Date(f.StartYear+1, time.July, 1, 0, 0, 0, 0, UgandaEAT).UTC()
		return from, to, nil
	case 1:
		return time.Date(f.StartYear, time.July, 1, 0, 0, 0, 0, UgandaEAT).UTC(),
			time.Date(f.StartYear, time.October, 1, 0, 0, 0, 0, UgandaEAT).UTC(), nil
	case 2:
		return time.Date(f.StartYear, time.October, 1, 0, 0, 0, 0, UgandaEAT).UTC(),
			time.Date(f.StartYear+1, time.January, 1, 0, 0, 0, 0, UgandaEAT).UTC(), nil
	case 3:
		return time.Date(f.StartYear+1, time.January, 1, 0, 0, 0, 0, UgandaEAT).UTC(),
			time.Date(f.StartYear+1, time.April, 1, 0, 0, 0, 0, UgandaEAT).UTC(), nil
	case 4:
		return time.Date(f.StartYear+1, time.April, 1, 0, 0, 0, 0, UgandaEAT).UTC(),
			time.Date(f.StartYear+1, time.July, 1, 0, 0, 0, 0, UgandaEAT).UTC(), nil
	default:
		return time.Time{}, time.Time{}, fmt.Errorf("reporting: quarter %d must be 0 or 1-4", quarter)
	}
}

// DHIS2Period returns the DHIS2 period identifier for Uganda's July-June FY.
func (f FY) DHIS2Period(quarter int) string {
	switch quarter {
	case 1:
		return fmt.Sprintf("%04dQ3", f.StartYear)
	case 2:
		return fmt.Sprintf("%04dQ4", f.StartYear)
	case 3:
		return fmt.Sprintf("%04dQ1", f.StartYear+1)
	case 4:
		return fmt.Sprintf("%04dQ2", f.StartYear+1)
	default:
		return fmt.Sprintf("%04dJuly", f.StartYear)
	}
}

// AnnualReportDeadline returns August 1 following the close of FY, aligning
// with MoH SP II §8.3 (Annual Performance Report compiled by August for the JRM).
func (f FY) AnnualReportDeadline() time.Time {
	return time.Date(f.StartYear+1, time.August, 1, 0, 0, 0, 0, UgandaEAT)
}
