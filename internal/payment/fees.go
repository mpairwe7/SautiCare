package payment

import (
	"fmt"
	"math"
	"math/bits"
)

const bpsDenom int64 = 10000

// FeeQuote is a provider fee with VAT on that fee. Amounts are UGX.
type FeeQuote struct {
	AmountUGX    int64
	FeeUGX       int64
	VATUGX       int64
	TotalCostUGX int64
	EffectiveBps int64
	Workflow     WorkflowKind
	PlanningOnly bool
}

func checkedMul(a, b int64) (int64, error) {
	if a == 0 || b == 0 {
		return 0, nil
	}
	if a < 0 || b < 0 {
		return 0, fmt.Errorf("payment: negative operand in monetary multiplication")
	}
	hi, lo := bits.Mul64(uint64(a), uint64(b))
	if hi != 0 || lo > math.MaxInt64 {
		return 0, fmt.Errorf("payment: integer overflow")
	}
	return int64(lo), nil
}

func applyBps(amount, bps int64) (int64, error) {
	prod, err := checkedMul(amount, bps)
	if err != nil {
		return 0, err
	}
	return prod / bpsDenom, nil
}

// EffectiveFeeBps is fee plus VAT on that fee, in basis points.
func EffectiveFeeBps(feeBps, vatBps int64) (int64, error) {
	vat, err := applyBps(feeBps, vatBps)
	if err != nil {
		return 0, err
	}
	if feeBps > math.MaxInt64-vat {
		return 0, fmt.Errorf("payment: integer overflow")
	}
	return feeBps + vat, nil
}

// QuotePercentFee computes a percent fee and VAT on that fee.
func QuotePercentFee(amount, feeBps, vatBps int64, wf WorkflowKind) (FeeQuote, error) {
	if amount <= 0 {
		return FeeQuote{}, fmt.Errorf("payment: amount must be positive")
	}
	fee, err := applyBps(amount, feeBps)
	if err != nil {
		return FeeQuote{}, err
	}
	vat, err := applyBps(fee, vatBps)
	if err != nil {
		return FeeQuote{}, err
	}
	if fee > math.MaxInt64-vat {
		return FeeQuote{}, fmt.Errorf("payment: integer overflow")
	}
	total := fee + vat
	eff, err := EffectiveFeeBps(feeBps, vatBps)
	if err != nil {
		return FeeQuote{}, err
	}
	return FeeQuote{AmountUGX: amount, FeeUGX: fee, VATUGX: vat, TotalCostUGX: total, EffectiveBps: eff, Workflow: wf}, nil
}

// QuoteFlatFee computes a flat UGX fee and VAT on that fee.
func QuoteFlatFee(amount, feeUGX, vatBps int64, wf WorkflowKind) (FeeQuote, error) {
	if amount <= 0 {
		return FeeQuote{}, fmt.Errorf("payment: amount must be positive")
	}
	if feeUGX < 0 {
		return FeeQuote{}, fmt.Errorf("payment: fee cannot be negative")
	}
	vat, err := applyBps(feeUGX, vatBps)
	if err != nil {
		return FeeQuote{}, err
	}
	if feeUGX > math.MaxInt64-vat {
		return FeeQuote{}, fmt.Errorf("payment: integer overflow")
	}
	total := feeUGX + vat
	var eff int64
	if total > 0 {
		prod, merr := checkedMul(total, bpsDenom)
		if merr != nil {
			return FeeQuote{}, merr
		}
		eff = prod / amount
	}
	return FeeQuote{AmountUGX: amount, FeeUGX: feeUGX, VATUGX: vat, TotalCostUGX: total, EffectiveBps: eff, Workflow: wf}, nil
}

// QuoteWorkflow returns the operational fee quote for one attempt.
func QuoteWorkflow(amount int64, wf WorkflowKind, rails Rails) (FeeQuote, error) {
	switch wf {
	case WorkflowDirectMoMo:
		return QuoteFlatFee(amount, rails.DirectMoMo.PayoutFeeUGX, rails.VATOnProviderFeeBps, wf)
	case WorkflowAggregatorPIN:
		return QuotePercentFee(amount, rails.Flutterwave.FeeBps, rails.VATOnProviderFeeBps, wf)
	case WorkflowMandateTelco:
		return QuoteInclusiveFee(amount, rails.Mandate.FeeBps, rails.VATOnProviderFeeBps, wf)
	default:
		return FeeQuote{}, fmt.Errorf("payment: unknown workflow %q", wf)
	}
}

// QuoteInclusiveFee treats feeBps as a VAT-inclusive planning rate and splits
// the gross fee into net fee and VAT. Mandate 118 bps is this kind of rate.
func QuoteInclusiveFee(amount, grossBps, vatBps int64, wf WorkflowKind) (FeeQuote, error) {
	if amount <= 0 {
		return FeeQuote{}, fmt.Errorf("payment: amount must be positive")
	}
	if grossBps < 0 || vatBps < 0 {
		return FeeQuote{}, fmt.Errorf("payment: fee and VAT cannot be negative")
	}
	gross, err := applyBps(amount, grossBps)
	if err != nil {
		return FeeQuote{}, err
	}
	if vatBps == 0 {
		return FeeQuote{AmountUGX: amount, FeeUGX: gross, TotalCostUGX: gross, EffectiveBps: grossBps, Workflow: wf}, nil
	}
	prod, err := checkedMul(gross, bpsDenom)
	if err != nil {
		return FeeQuote{}, err
	}
	fee := prod / (bpsDenom + vatBps)
	return FeeQuote{AmountUGX: amount, FeeUGX: fee, VATUGX: gross - fee, TotalCostUGX: gross, EffectiveBps: grossBps, Workflow: wf}, nil
}

// QuotePesapal returns the Pesapal-class planning quote (higher than Flutterwave).
func QuotePesapal(amount int64, rails Rails) (FeeQuote, error) {
	return QuotePercentFee(amount, rails.Pesapal.FeeBps, rails.VATOnProviderFeeBps, WorkflowAggregatorPIN)
}

// HybridBlend is a planning figure: mandate share plus PIN share.
type HybridBlend struct {
	FeeBps          int64
	FailBps         int64
	MandateShareBps int64
	PINShareBps     int64
	PlanningOnly    bool
}

// PlanHybrid computes the 70/30 planning blend. It is not a runtime tariff.
func PlanHybrid(rails Rails) (HybridBlend, error) {
	if err := rails.Validate(); err != nil {
		return HybridBlend{}, err
	}
	pinEff, err := EffectiveFeeBps(rails.Flutterwave.FeeBps, rails.VATOnProviderFeeBps)
	if err != nil {
		return HybridBlend{}, err
	}
	// Mandate fee_bps is the planning effective rate (~1.18%), not a second VAT base.
	mandateEff := rails.Mandate.FeeBps
	feeNum, err := checkedMul(rails.Hybrid.MandateShareBps, mandateEff)
	if err != nil {
		return HybridBlend{}, err
	}
	pinPart, err := checkedMul(rails.Hybrid.PINShareBps, pinEff)
	if err != nil {
		return HybridBlend{}, err
	}
	if feeNum > math.MaxInt64-pinPart {
		return HybridBlend{}, fmt.Errorf("payment: integer overflow")
	}
	failNum, err := checkedMul(rails.Hybrid.MandateShareBps, rails.Mandate.CollectFailBps)
	if err != nil {
		return HybridBlend{}, err
	}
	pinFail, err := checkedMul(rails.Hybrid.PINShareBps, rails.Aggregator.PINFailBps)
	if err != nil {
		return HybridBlend{}, err
	}
	if failNum > math.MaxInt64-pinFail {
		return HybridBlend{}, fmt.Errorf("payment: integer overflow")
	}
	return HybridBlend{
		FeeBps:          (feeNum + pinPart) / bpsDenom,
		FailBps:         (failNum + pinFail) / bpsDenom,
		MandateShareBps: rails.Hybrid.MandateShareBps,
		PINShareBps:     rails.Hybrid.PINShareBps,
		PlanningOnly:    true,
	}, nil
}

// ServiceVAT returns the base-case VAT on a Sauti service amount. It never
// silently returns the 0% upside while the URA ruling is pending.
func ServiceVAT(amount int64, rails Rails) (int64, error) {
	if amount < 0 {
		return 0, fmt.Errorf("payment: amount cannot be negative")
	}
	bps := rails.SautiServiceVATBps
	if rulingPending(rails.URAPrivateRuling) && bps != 1800 {
		return 0, fmt.Errorf("payment: Sauti service VAT stays 18%% until a URA ruling")
	}
	return applyBps(amount, bps)
}

// TelcoFailBps returns the planning fail rate for the telco rail. Without a
// written airtime/MoMo mandate it uses the SMS+link rate, never 6%.
func TelcoFailBps(rails Rails) int64 {
	if rails.TelcoDeductionWritten {
		return rails.Telco.WrittenAirtimeFailBps
	}
	return rails.Telco.SMSLinkFailBps
}
