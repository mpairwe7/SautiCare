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
	TransportMode       string
	ArrivalGrade        string
	AuditRef            string
	RespondersAttended  int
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

// EvaluateUnitCosts computes observed operational unit costs across inputs.
func EvaluateUnitCosts(inputs []IncidentCostInput, rates CostRates, monthsActive int, trainedResponders int) (HTAEvaluation, error) {
	if err := rates.Validate(); err != nil {
		return HTAEvaluation{}, err
	}
	if monthsActive < 0 || trainedResponders < 0 {
		return HTAEvaluation{}, errors.New("financing: monthsActive and trainedResponders must be non-negative")
	}

	ev := HTAEvaluation{
		Currency:               rates.Currency,
		ObservedOnly:           true,
		CallerFeeUGX:           0,
		Disclaimer:             "Observed operational unit costs only; zero caller fees; no modelled DALY or mortality estimates (Model Card §6).",
		FixedHostingAndCodeUGX: int64(monthsActive) * (rates.MonthlyHostingUGX + rates.MonthlyUSSDCodeUGX),
		TrainingCostUGX:        int64(trainedResponders) * rates.TrainingCostPerResponderUG,
		ByFundingSource:        map[FundingSource]FundingSlice{},
	}

	telecomPerIncident := rates.AvgUSSDSessionsPerIncident*rates.USSDSessionUGX +
		rates.AvgSMSPerIncident*rates.SMSUGX +
		rates.AvgVoiceMinutesPerIncident*rates.VoiceMinuteUGX
	payoutEach := rates.meanPayoutPerResponder()

	var rmncahVarCost int64
	for _, in := range inputs {
		src := in.FundingSource
		if src == "" {
			src = DefaultFundingSource(in.Category, in.AgeBand)
		}
		if !src.Valid() {
			return HTAEvaluation{}, fmt.Errorf("financing: unknown funding source %q", src)
		}
		if in.RespondersAttended < 0 {
			return HTAEvaluation{}, fmt.Errorf("financing: negative responders_attended %d", in.RespondersAttended)
		}
		varCost := telecomPerIncident + int64(in.RespondersAttended)*(payoutEach+rates.MoMoTransferFeeUGX)

		ev.IncidentCount++
		ev.VariableCostUGX += varCost
		if in.ArrivalGrade == ArrivalGradeCorroborated {
			ev.CorroboratedArrivals++
		}
		isRMNCAH := in.Category == "obstetric" || in.AgeBand == "newborn" || in.AgeBand == "under_5"
		if isRMNCAH {
			ev.RMNCAHIncidents++
			rmncahVarCost += varCost
		}
		if in.ResolvedOnScene && in.T5 != nil && in.TransportMode != reporting.TransportAmbulance &&
			(in.Severity == incident.SevRed || in.Severity == incident.SevYellow) {
			ev.AmbulanceDispatchesSaved++
		}
		sl := ev.ByFundingSource[src]
		sl.Incidents++
		sl.VariableCostUGX += varCost
		ev.ByFundingSource[src] = sl
	}

	ev.TotalCostUGX = ev.VariableCostUGX + ev.FixedHostingAndCodeUGX + ev.TrainingCostUGX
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
