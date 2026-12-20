package financing

import (
	"errors"
	"fmt"
	"math"
	"time"

	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/reporting"
)

// IncidentCostInput carries non-PII facts needed for observed unit-cost
// accounting and RBF verification.
type IncidentCostInput struct {
	Category            string
	AgeBand             string
	Severity            incident.Severity
	DestinationFacility string
	FacilityOrgUnit     string
	FacilityMFLCode     string
	TransportMode       string
	ArrivalGrade        string
	AuditRef            string
	RespondersByRole    map[string]int
	ResolvedOnScene     bool
	FundingSource       FundingSource
	T1                  time.Time
	T5, T7              *time.Time
}

// FundingSlice summarizes incident volume and variable cost attributed to one pool.
type FundingSlice struct {
	Incidents       int   `json:"incidents"`
	VariableCostUGX int64 `json:"variable_cost_ugx"`
}

// HTAEvaluation is an observed-only unit-cost and operational efficiency
// summary aligned to MoH SP II SI 5.4-5.5 Health Economic Evaluations.
type HTAEvaluation struct {
	Currency                         string                         `json:"currency"`
	ObservedOnly                     bool                           `json:"observed_only"`
	CallerFeeUGX                     int64                          `json:"caller_fee_ugx"`
	Disclaimer                       string                         `json:"disclaimer"`
	IncidentCount                    int                            `json:"incident_count"`
	CorroboratedArrivals             int                            `json:"corroborated_arrivals"`
	RMNCAHIncidents                  int                            `json:"rmncah_incidents"`
	AmbulanceDispatchesSaved         int                            `json:"ambulance_dispatches_saved"`
	VariableCostUGX                  int64                          `json:"variable_cost_ugx"`
	FixedHostingAndCodeUGX           int64                          `json:"fixed_hosting_and_code_ugx"`
	TrainingCostUGX                  int64                          `json:"training_cost_ugx"`
	TotalCostUGX                     int64                          `json:"total_cost_ugx"`
	TotalCostUSD                     float64                        `json:"total_cost_usd"`
	CostPerIncidentUGX               int64                          `json:"cost_per_incident_ugx"`
	CostPerCorroboratedArrivalUGX    int64                          `json:"cost_per_corroborated_arrival_ugx"`
	VariableCostPerRMNCAHIncidentUGX int64                          `json:"variable_cost_per_rmncah_incident_ugx"`
	ByFundingSource                  map[FundingSource]FundingSlice `json:"by_funding_source"`
}

// EvaluateUnitCosts computes observed operational unit costs across inputs
// using checked 64-bit integer arithmetic and role-specific responder rates.
func EvaluateUnitCosts(inputs []IncidentCostInput, rates CostRates, monthsActive int, trainedResponders int) (HTAEvaluation, error) {
	if err := rates.Validate(); err != nil {
		return HTAEvaluation{}, err
	}
	if monthsActive < 0 || trainedResponders < 0 {
		return HTAEvaluation{}, errors.New("financing: monthsActive and trainedResponders must be non-negative")
	}

	monthlyFixed, err := checkedAdd(rates.MonthlyHostingUGX, rates.MonthlyUSSDCodeUGX)
	if err != nil {
		return HTAEvaluation{}, fmt.Errorf("financing: monthly fixed cost: %w", err)
	}
	fixedTotal, err := checkedMul(int64(monthsActive), monthlyFixed)
	if err != nil {
		return HTAEvaluation{}, fmt.Errorf("financing: fixed hosting cost: %w", err)
	}
	trainingTotal, err := checkedMul(int64(trainedResponders), rates.TrainingCostPerResponderUG)
	if err != nil {
		return HTAEvaluation{}, fmt.Errorf("financing: training cost: %w", err)
	}

	ussdCost, err := checkedMul(rates.AvgUSSDSessionsPerIncident, rates.USSDSessionUGX)
	if err != nil {
		return HTAEvaluation{}, fmt.Errorf("financing: ussd cost: %w", err)
	}
	smsCost, err := checkedMul(rates.AvgSMSPerIncident, rates.SMSUGX)
	if err != nil {
		return HTAEvaluation{}, fmt.Errorf("financing: sms cost: %w", err)
	}
	voiceCost, err := checkedMul(rates.AvgVoiceMinutesPerIncident, rates.VoiceMinuteUGX)
	if err != nil {
		return HTAEvaluation{}, fmt.Errorf("financing: voice cost: %w", err)
	}
	telecomPerIncident, err := checkedAdd(ussdCost, smsCost)
	if err != nil {
		return HTAEvaluation{}, fmt.Errorf("financing: telecom cost: %w", err)
	}
	telecomPerIncident, err = checkedAdd(telecomPerIncident, voiceCost)
	if err != nil {
		return HTAEvaluation{}, fmt.Errorf("financing: telecom cost: %w", err)
	}

	ev := HTAEvaluation{
		Currency:               rates.Currency,
		ObservedOnly:           true,
		CallerFeeUGX:           0,
		Disclaimer:             "Observed operational unit costs only; zero caller fees; no modelled DALY or mortality estimates (Model Card §6).",
		FixedHostingAndCodeUGX: fixedTotal,
		TrainingCostUGX:        trainingTotal,
		ByFundingSource:        map[FundingSource]FundingSlice{},
	}

	var rmncahVarCost int64
	for _, in := range inputs {
		src := in.FundingSource
		if src == "" {
			src = DefaultFundingSource(in.Category, in.AgeBand)
		}
		if !src.Valid() {
			return HTAEvaluation{}, fmt.Errorf("financing: unknown funding source %q", src)
		}
		varCost := telecomPerIncident
		for role, count := range in.RespondersByRole {
			if count < 0 {
				return HTAEvaluation{}, fmt.Errorf("financing: negative responder count %d for role %q", count, role)
			}
			if count == 0 {
				continue
			}
			payout, ok := rates.ResponderPayoutUGX[role]
			if !ok {
				return HTAEvaluation{}, fmt.Errorf("financing: no payout rate configured for role %q", role)
			}
			perResp, err := checkedAdd(payout, rates.MoMoTransferFeeUGX)
			if err != nil {
				return HTAEvaluation{}, fmt.Errorf("financing: payout+fee for %q: %w", role, err)
			}
			roleCost, err := checkedMul(int64(count), perResp)
			if err != nil {
				return HTAEvaluation{}, fmt.Errorf("financing: role cost for %q: %w", role, err)
			}
			varCost, err = checkedAdd(varCost, roleCost)
			if err != nil {
				return HTAEvaluation{}, fmt.Errorf("financing: incident variable cost: %w", err)
			}
		}

		ev.IncidentCount++
		ev.VariableCostUGX, err = checkedAdd(ev.VariableCostUGX, varCost)
		if err != nil {
			return HTAEvaluation{}, fmt.Errorf("financing: total variable cost: %w", err)
		}
		if in.ArrivalGrade == ArrivalGradeCorroborated {
			ev.CorroboratedArrivals++
		}
		isRMNCAH := in.Category == "obstetric" || in.AgeBand == "newborn" || in.AgeBand == "under_5"
		if isRMNCAH {
			ev.RMNCAHIncidents++
			rmncahVarCost, err = checkedAdd(rmncahVarCost, varCost)
			if err != nil {
				return HTAEvaluation{}, fmt.Errorf("financing: rmncah variable cost: %w", err)
			}
		}
		if in.ResolvedOnScene && in.T5 != nil && in.TransportMode != reporting.TransportAmbulance &&
			(in.Severity == incident.SevRed || in.Severity == incident.SevYellow) {
			ev.AmbulanceDispatchesSaved++
		}
		sl := ev.ByFundingSource[src]
		sl.Incidents++
		sl.VariableCostUGX, err = checkedAdd(sl.VariableCostUGX, varCost)
		if err != nil {
			return HTAEvaluation{}, fmt.Errorf("financing: funding slice cost: %w", err)
		}
		ev.ByFundingSource[src] = sl
	}

	subTotal, err := checkedAdd(ev.VariableCostUGX, ev.FixedHostingAndCodeUGX)
	if err != nil {
		return HTAEvaluation{}, fmt.Errorf("financing: total cost: %w", err)
	}
	ev.TotalCostUGX, err = checkedAdd(subTotal, ev.TrainingCostUGX)
	if err != nil {
		return HTAEvaluation{}, fmt.Errorf("financing: total cost: %w", err)
	}
	ev.TotalCostUSD = math.Round((float64(ev.TotalCostUGX)/float64(rates.UGXPerUSD))*100) / 100
	if ev.IncidentCount > 0 {
		ev.CostPerIncidentUGX = ev.TotalCostUGX / int64(ev.IncidentCount)
	}
	if ev.CorroboratedArrivals > 0 {
		ev.CostPerCorroboratedArrivalUGX = ev.TotalCostUGX / int64(ev.CorroboratedArrivals)
	}
	if ev.RMNCAHIncidents > 0 {
		ev.VariableCostPerRMNCAHIncidentUGX = rmncahVarCost / int64(ev.RMNCAHIncidents)
	}
	return ev, nil
}
