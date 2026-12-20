package financing

import (
	"cmp"
	"slices"
	"strings"

	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/reporting"
)

// RBF indicator codes aligned to MoH Strategic Plan II PHC/Hospital RBF priorities.
const (
	RBFIndicatorObstetric = "RMNCAH_OBSTETRIC_REFERRAL"
	RBFIndicatorNewborn   = "RMNCAH_NEWBORN_REFERRAL"
	RBFIndicatorTrauma    = "EMS_TRAUMA_REFERRAL"
	RBFIndicatorOther     = "EMS_OTHER_REFERRAL"
)

// RBFClaimLine is one verified facility-level RBF claim aggregate (zero PII).
type RBFClaimLine struct {
	FacilityID      string `json:"facility_id"`
	FacilityMFLCode string `json:"facility_mfl_code,omitempty"`
	FacilityOrgUnit string `json:"facility_org_unit"`
	Indicator       string `json:"indicator"`
	VerifiedCount   int    `json:"verified_count"`
}

// RBFExclusions records why incidents were excluded from verified RBF claims
// for transparent audit reconciliation (open item O5).
type RBFExclusions struct {
	OutOfWindow               int `json:"out_of_window"`
	UnverifiedArrival         int `json:"unverified_arrival"`
	MissingAuditRef           int `json:"missing_audit_ref"`
	IncompleteFacilityArrival int `json:"incomplete_facility_arrival"`
}

// RBFClaimPack is a non-PII, audit-verified Results-Based Financing referral
// claim summary for one Uganda financial year window (ADR-0048).
type RBFClaimPack struct {
	FiscalYear    string         `json:"fiscal_year"`
	Quarter       int            `json:"quarter"`
	DHIS2Period   string         `json:"dhis2_period"`
	VerifiedTotal int            `json:"verified_total"`
	Excluded      RBFExclusions  `json:"excluded"`
	Claims        []RBFClaimLine `json:"claims"`
}

func rbfIndicator(category, ageBand string) string {
	switch {
	case ageBand == "newborn":
		return RBFIndicatorNewborn
	case category == "obstetric":
		return RBFIndicatorObstetric
	case category == "trauma":
		return RBFIndicatorTrauma
	default:
		return RBFIndicatorOther
	}
}

// BuildRBFClaimPack filters inputs through strict RBF verification gates
// (corroborated arrival + non-empty audit reference + server T7 + destination
// facility) within the Uganda FY window and aggregates claims by facility and
// indicator with zero personal data.
func BuildRBFClaimPack(inputs []IncidentCostInput, gaz location.File, fy reporting.FY, quarter int) (RBFClaimPack, error) {
	from, to, err := fy.Window(quarter)
	if err != nil {
		return RBFClaimPack{}, err
	}
	facMap := make(map[string]location.Facility, len(gaz.Facilities))
	for _, f := range gaz.Facilities {
		facMap[f.ID] = f
	}
	pack := RBFClaimPack{
		FiscalYear:  fy.String(),
		Quarter:     quarter,
		DHIS2Period: fy.DHIS2Period(quarter),
	}
	type key struct{ facID, facOU, facMFL, ind string }
	counts := map[key]int{}
	for _, in := range inputs {
		if in.T1.Before(from) || !in.T1.Before(to) {
			pack.Excluded.OutOfWindow++
			continue
		}
		if in.ArrivalGrade != ArrivalGradeCorroborated {
			pack.Excluded.UnverifiedArrival++
			continue
		}
		if strings.TrimSpace(in.AuditRef) == "" {
			pack.Excluded.MissingAuditRef++
			continue
		}
		if in.T7 == nil || in.DestinationFacility == "" {
			pack.Excluded.IncompleteFacilityArrival++
			continue
		}
		f := facMap[in.DestinationFacility]
		ou := in.FacilityOrgUnit
		if ou == "" {
			ou = f.DHIS2OrgUnitID
		}
		if ou == "" {
			ou = f.MFLCode
		}
		if ou == "" {
			ou = in.DestinationFacility
		}
		mfl := in.FacilityMFLCode
		if mfl == "" {
			mfl = f.MFLCode
		}
		k := key{facID: in.DestinationFacility, facOU: ou, facMFL: mfl, ind: rbfIndicator(in.Category, in.AgeBand)}
		counts[k]++
		pack.VerifiedTotal++
	}

	keys := make([]key, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b key) int {
		return cmp.Or(
			cmp.Compare(a.facID, b.facID),
			cmp.Compare(a.facOU, b.facOU),
			cmp.Compare(a.facMFL, b.facMFL),
			cmp.Compare(a.ind, b.ind),
		)
	})

	pack.Claims = make([]RBFClaimLine, 0, len(keys))
	for _, k := range keys {
		pack.Claims = append(pack.Claims, RBFClaimLine{
			FacilityID:      k.facID,
			FacilityMFLCode: k.facMFL,
			FacilityOrgUnit: k.facOU,
			Indicator:       k.ind,
			VerifiedCount:   counts[k],
		})
	}
	return pack, nil
}
