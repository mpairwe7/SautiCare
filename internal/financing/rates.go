// Package financing computes observed unit-cost / HTA economic evaluations,
// blended server-side funding attribution, and tamper-evident Results-Based
// Financing (RBF) verified referral claim packs aligned with Uganda's MoH
// Strategic Plan II (2025/26-2029/30) (ADR-0048).
//
// Callers are never charged and never screened for insurance on intake.
// All metrics are strictly observed operational counts and costs (Model Card §6).
package financing

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"math/bits"
	"slices"

	"go.yaml.in/yaml/v4"
)

// FundingSource names a server-side financing pool for blended accounting.
type FundingSource string

const (
	FundingPilotGrant      FundingSource = "pilot_grant"
	FundingGoUPHCRBF       FundingSource = "gou_phc_rbf"
	FundingGoUHospitalRBF  FundingSource = "gou_hospital_rbf"
	FundingThirdPartyMotor FundingSource = "third_party_motor_pool"
	FundingHDPRMNCAH       FundingSource = "hdp_rmncah"
	FundingPPPHCorporate   FundingSource = "ppph_corporate"
)

var validFundingSources = []FundingSource{
	FundingPilotGrant, FundingGoUPHCRBF, FundingGoUHospitalRBF,
	FundingThirdPartyMotor, FundingHDPRMNCAH, FundingPPPHCorporate,
}

// Valid reports whether s is a recognised funding source.
func (s FundingSource) Valid() bool {
	return slices.Contains(validFundingSources, s)
}

// DefaultFundingSource assigns the default server-side accounting pool for an
// incident when no explicit funding source is tagged.
func DefaultFundingSource(category, ageBand string) FundingSource {
	if category == "obstetric" || ageBand == "newborn" {
		return FundingGoUPHCRBF
	}
	if category == "trauma" {
		return FundingThirdPartyMotor
	}
	return FundingPilotGrant
}

// Arrival grades matching M3 verification taxonomy (ADR-0031, ADR-0048).
const (
	ArrivalGradeCorroborated = "corroborated"
	ArrivalGradeAttested     = "attested"
	ArrivalGradeConflicting  = "conflicting"
	ArrivalGradeNone         = "none"
)

// CostRates holds ungated UGX operational unit costs (config/cost_rates.yaml).
type CostRates struct {
	Currency                   string           `yaml:"currency"`
	UGXPerUSD                  int64            `yaml:"ugx_per_usd"`
	ResponderPayoutUGX         map[string]int64 `yaml:"responder_payout_ugx"`
	MoMoTransferFeeUGX         int64            `yaml:"momo_transfer_fee_ugx"`
	USSDSessionUGX             int64            `yaml:"ussd_session_ugx"`
	SMSUGX                     int64            `yaml:"sms_ugx"`
	VoiceMinuteUGX             int64            `yaml:"voice_minute_ugx"`
	MonthlyHostingUGX          int64            `yaml:"monthly_hosting_ugx"`
	MonthlyUSSDCodeUGX         int64            `yaml:"monthly_ussd_code_ugx"`
	TrainingCostPerResponderUG int64            `yaml:"training_cost_per_responder_ugx"`
	AvgUSSDSessionsPerIncident int64            `yaml:"avg_ussd_sessions_per_incident"`
	AvgSMSPerIncident          int64            `yaml:"avg_sms_per_incident"`
	AvgVoiceMinutesPerIncident int64            `yaml:"avg_voice_minutes_per_incident"`
	AvgRespondersPerIncident   int64            `yaml:"avg_responders_per_incident"`
}

// ParseCostRates strictly decodes and validates a cost_rates.yaml document.
func ParseCostRates(data []byte) (CostRates, error) {
	var r CostRates
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&r); err != nil {
		if errors.Is(err, io.EOF) {
			return CostRates{}, errors.New("financing: empty cost rates file")
		}
		return CostRates{}, fmt.Errorf("financing: cost rates: %w", err)
	}
	if err := r.Validate(); err != nil {
		return CostRates{}, err
	}
	return r, nil
}

// Validate rejects non-positive exchange rates or negative cost entries.
func (r CostRates) Validate() error {
	if r.Currency != "UGX" {
		return fmt.Errorf("financing: currency %q must be UGX", r.Currency)
	}
	if r.UGXPerUSD <= 0 {
		return errors.New("financing: ugx_per_usd must be positive")
	}
	for role, amt := range r.ResponderPayoutUGX {
		if amt < 0 {
			return fmt.Errorf("financing: negative payout for %s", role)
		}
	}
	for name, v := range map[string]int64{
		"momo_transfer_fee_ugx":           r.MoMoTransferFeeUGX,
		"ussd_session_ugx":                r.USSDSessionUGX,
		"sms_ugx":                         r.SMSUGX,
		"voice_minute_ugx":                r.VoiceMinuteUGX,
		"monthly_hosting_ugx":             r.MonthlyHostingUGX,
		"monthly_ussd_code_ugx":           r.MonthlyUSSDCodeUGX,
		"training_cost_per_responder_ugx": r.TrainingCostPerResponderUG,
		"avg_ussd_sessions_per_incident":  r.AvgUSSDSessionsPerIncident,
		"avg_sms_per_incident":            r.AvgSMSPerIncident,
		"avg_voice_minutes_per_incident":  r.AvgVoiceMinutesPerIncident,
		"avg_responders_per_incident":     r.AvgRespondersPerIncident,
	} {
		if v < 0 {
			return fmt.Errorf("financing: %s cannot be negative", name)
		}
	}
	return nil
}

func checkedAdd(a, b int64) (int64, error) {
	if (b > 0 && a > math.MaxInt64-b) || (b < 0 && a < math.MinInt64-b) {
		return 0, errors.New("integer overflow")
	}
	return a + b, nil
}

func checkedMul(a, b int64) (int64, error) {
	if a == 0 || b == 0 {
		return 0, nil
	}
	if a < 0 || b < 0 {
		return 0, errors.New("negative operand in monetary multiplication")
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if hi != 0 || lo > math.MaxInt64 {
		return 0, errors.New("integer overflow")
	}
	return int64(lo), nil
}
