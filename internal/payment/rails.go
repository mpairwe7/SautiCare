package payment

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"

	"go.yaml.in/yaml/v4"
)

// Direction is the money flow. Payouts to responders are the product
// promise. Collection is a later financing rail and stays off in dispatch.
type Direction string

const (
	DirectionPayout     Direction = "payout"
	DirectionCollection Direction = "collection"
)

// WorkflowKind is one of the three payment rails.
type WorkflowKind string

const (
	WorkflowDirectMoMo    WorkflowKind = "direct_momo"
	WorkflowAggregatorPIN WorkflowKind = "aggregator_pin"
	WorkflowMandateTelco  WorkflowKind = "mandate_telco"
)

// Network is a Ugandan mobile-money network. It is not a phone number.
type Network string

const (
	NetworkMTN    Network = "mtn"
	NetworkAirtel Network = "airtel"
)

// Capability is the provider class a caller asks the selector to use.
type Capability string

const (
	CapDirectMoMo    Capability = "direct_momo"
	CapAggregatorPIN Capability = "aggregator_pin"
	CapMandateTelco  Capability = "mandate_telco"
)

// DirectMoMoRates holds the direct MTN/Airtel rail.
type DirectMoMoRates struct {
	PayoutFeeUGX     int64 `yaml:"payout_fee_ugx"`
	CollectionFeeBps int64 `yaml:"collection_fee_bps"`
	PromptFailBps    int64 `yaml:"prompt_fail_bps"`
}

// NamedFee is a percent fee in basis points.
type NamedFee struct {
	FeeBps int64 `yaml:"fee_bps"`
}

// AggregatorRates holds PIN-every-attempt aggregator defaults.
type AggregatorRates struct {
	PINFailBps      int64 `yaml:"pin_fail_bps"`
	PINFailLowBps   int64 `yaml:"pin_fail_low_bps"`
	PINFailHighBps  int64 `yaml:"pin_fail_high_bps"`
	ReminderThenPIN bool  `yaml:"reminder_then_pin"`
	AutoDebit       bool  `yaml:"auto_debit"`
}

// MandateRates holds mandate completion and collect defaults.
type MandateRates struct {
	CompletionBps  int64 `yaml:"completion_bps"`
	FeeBps         int64 `yaml:"fee_bps"`
	CollectFailBps int64 `yaml:"collect_fail_bps"`
}

// TelcoRates holds telco-channel defaults. SMS+link is the default.
type TelcoRates struct {
	SMSLinkFailBps        int64 `yaml:"sms_link_fail_bps"`
	WrittenAirtimeFailBps int64 `yaml:"written_airtime_fail_bps"`
	WrittenChurnBps       int64 `yaml:"written_churn_bps"`
}

// HybridRates holds the planning blend of mandate and PIN rails.
type HybridRates struct {
	MandateShareBps int64 `yaml:"mandate_share_bps"`
	PINShareBps     int64 `yaml:"pin_share_bps"`
}

// Rails is the gated-as-placeholder payment configuration.
type Rails struct {
	Status                         string          `yaml:"status"`
	Disclaimer                     string          `yaml:"disclaimer"`
	CollectionRuntime              bool            `yaml:"collection_runtime"`
	DirectMoMoPayoutContracted     bool            `yaml:"direct_momo_payout_contracted"`
	DirectMoMoCollectionContracted bool            `yaml:"direct_momo_collection_contracted"`
	TelcoDeductionWritten          bool            `yaml:"telco_deduction_written"`
	VATOnProviderFeeBps            int64           `yaml:"vat_on_provider_fee_bps"`
	SautiServiceVATBps             int64           `yaml:"sauti_service_vat_bps"`
	SautiServiceVATUpsideBps       int64           `yaml:"sauti_service_vat_upside_bps"`
	URAPrivateRuling               string          `yaml:"ura_private_ruling"`
	IRAClassification              string          `yaml:"ira_classification"`
	DirectMoMo                     DirectMoMoRates `yaml:"direct_momo"`
	Flutterwave                    NamedFee        `yaml:"flutterwave"`
	Pesapal                        NamedFee        `yaml:"pesapal"`
	Aggregator                     AggregatorRates `yaml:"aggregator"`
	Mandate                        MandateRates    `yaml:"mandate"`
	Telco                          TelcoRates      `yaml:"telco"`
	Hybrid                         HybridRates     `yaml:"hybrid"`
	EgressHosts                    []string        `yaml:"egress_hosts"`
}

// LabDefaults returns the repository planning defaults. They match
// config/payment_rails.yaml and stay pending contracts.
func LabDefaults() Rails {
	return Rails{
		Status:                         "placeholder",
		Disclaimer:                     "Planning assumptions pending MTN/Airtel/aggregator/mandate contracts, a URA private ruling on VAT, and an IRA opinion. Not live tariffs. Callers are never charged.",
		CollectionRuntime:              false,
		DirectMoMoPayoutContracted:     false,
		DirectMoMoCollectionContracted: false,
		TelcoDeductionWritten:          false,
		VATOnProviderFeeBps:            1800,
		SautiServiceVATBps:             1800,
		SautiServiceVATUpsideBps:       0,
		URAPrivateRuling:               "pending",
		IRAClassification:              "pending_legal_gate",
		DirectMoMo: DirectMoMoRates{
			PayoutFeeUGX:     1000,
			CollectionFeeBps: 0,
			PromptFailBps:    0,
		},
		Flutterwave: NamedFee{FeeBps: 300},
		Pesapal:     NamedFee{FeeBps: 350},
		Aggregator: AggregatorRates{
			PINFailBps:      3500,
			PINFailLowBps:   3000,
			PINFailHighBps:  4000,
			ReminderThenPIN: true,
			AutoDebit:       false,
		},
		Mandate: MandateRates{
			CompletionBps:  6500,
			FeeBps:         118,
			CollectFailBps: 1100,
		},
		Telco: TelcoRates{
			SMSLinkFailBps:        4000,
			WrittenAirtimeFailBps: 600,
			WrittenChurnBps:       550,
		},
		Hybrid: HybridRates{
			MandateShareBps: 7000,
			PINShareBps:     3000,
		},
		EgressHosts: []string{},
	}
}

// ParseRails strictly decodes and validates payment_rails.yaml bytes.
func ParseRails(data []byte) (Rails, error) {
	var r Rails
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&r); err != nil {
		if errors.Is(err, io.EOF) {
			return Rails{}, errors.New("payment: empty rails file")
		}
		return Rails{}, fmt.Errorf("payment: rails: %w", err)
	}
	if err := r.Validate(); err != nil {
		return Rails{}, err
	}
	return r, nil
}

// LoadRailsFile reads and parses a rails file.
func LoadRailsFile(path string) (Rails, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Rails{}, fmt.Errorf("payment: rails: %w", err)
	}
	return ParseRails(data)
}

// Validate rejects inverted failure bands, a silent zero VAT, fake
// auto-debit, and a telco rail that assumes airtime deduction without a
// written method.
func (r Rails) Validate() error {
	if r.Status != "placeholder" && r.Status != "approved" {
		return fmt.Errorf("payment: rails status %q must be placeholder or approved", r.Status)
	}
	if r.URAPrivateRuling == "" {
		return errors.New("payment: URA private ruling state is required")
	}
	if rulingPending(r.URAPrivateRuling) && r.VATOnProviderFeeBps != 1800 {
		return errors.New("payment: VAT on provider fees stays 18% until a URA ruling")
	}
	if rulingPending(r.URAPrivateRuling) && r.SautiServiceVATBps != 1800 {
		return errors.New("payment: Sauti service VAT stays 18% until a URA ruling")
	}
	if r.SautiServiceVATBps < 0 || r.SautiServiceVATUpsideBps < 0 || r.VATOnProviderFeeBps < 0 {
		return errors.New("payment: VAT rates cannot be negative")
	}
	if r.IRAClassification == "" {
		return errors.New("payment: IRA classification is a legal gate, not a silent tax zero")
	}
	if r.Aggregator.AutoDebit {
		return errors.New("payment: aggregator PIN rail must not fake auto-debit")
	}
	if r.Aggregator.PINFailBps < r.Aggregator.PINFailLowBps || r.Aggregator.PINFailBps > r.Aggregator.PINFailHighBps {
		return errors.New("payment: aggregator PIN fail must sit in the 30-40% planning band")
	}
	if r.Aggregator.PINFailLowBps < 3000 || r.Aggregator.PINFailHighBps > 4000 {
		return errors.New("payment: PIN-every-month fail is 30-40%, not 6%")
	}
	if r.Mandate.CompletionBps <= 0 || r.Mandate.CompletionBps >= 10000 {
		return errors.New("payment: mandate completion must be a planning rate between 0 and 100%")
	}
	if r.Telco.SMSLinkFailBps < 4000 {
		return errors.New("payment: SMS+payment-link fail is at least 40%")
	}
	for _, bps := range []int64{
		r.VATOnProviderFeeBps, r.SautiServiceVATBps, r.SautiServiceVATUpsideBps,
		r.DirectMoMo.CollectionFeeBps, r.DirectMoMo.PromptFailBps,
		r.Flutterwave.FeeBps, r.Pesapal.FeeBps,
		r.Aggregator.PINFailBps, r.Aggregator.PINFailLowBps, r.Aggregator.PINFailHighBps,
		r.Mandate.CompletionBps, r.Mandate.FeeBps, r.Mandate.CollectFailBps,
		r.Telco.SMSLinkFailBps, r.Telco.WrittenAirtimeFailBps, r.Telco.WrittenChurnBps,
		r.Hybrid.MandateShareBps, r.Hybrid.PINShareBps,
	} {
		if bps < 0 || bps > 10000 {
			return errors.New("payment: planning rates must stay between 0 and 100%")
		}
	}
	if r.Hybrid.MandateShareBps+r.Hybrid.PINShareBps != 10000 {
		return errors.New("payment: hybrid shares must sum to 100%")
	}
	if r.DirectMoMo.PayoutFeeUGX < 0 {
		return errors.New("payment: direct MoMo payout fee cannot be negative")
	}
	if len(r.EgressHosts) > 0 {
		return errors.New("payment: egress allowlist stays empty until contracts and the DPO sign it")
	}
	if !r.TelcoDeductionWritten && r.Telco.WrittenAirtimeFailBps == r.Telco.SMSLinkFailBps {
		return errors.New("payment: telco SMS+link fail must stay distinct from a written airtime mandate")
	}
	return nil
}

func rulingPending(state string) bool {
	return state == "" || state == "pending"
}

// SelectContext is the selector input: money direction and provider class.
type SelectContext struct {
	Direction               Direction
	Capability              Capability
	Network                 Network
	MandateActive           bool
	LabCollection           bool
	AllowUncontractedDirect bool
}

// Select chooses a workflow from payout vs collection and provider capability.
func Select(ctx SelectContext, rails Rails) (WorkflowKind, error) {
	if ctx.Direction != DirectionPayout && ctx.Direction != DirectionCollection {
		return "", fmt.Errorf("payment: unknown direction %q", ctx.Direction)
	}
	if ctx.Direction == DirectionCollection && !rails.CollectionRuntime && !ctx.LabCollection {
		return "", errors.New("payment: collection is not a dispatch runtime feature; callers are never charged")
	}
	cap := ctx.Capability
	if cap == "" {
		if ctx.Direction == DirectionPayout {
			cap = CapDirectMoMo
		} else if ctx.MandateActive && rails.TelcoDeductionWritten {
			cap = CapMandateTelco
		} else {
			cap = CapAggregatorPIN
		}
	}
	switch cap {
	case CapDirectMoMo:
		if ctx.Network != "" && ctx.Network != NetworkMTN && ctx.Network != NetworkAirtel {
			return "", fmt.Errorf("payment: direct MoMo network %q is not MTN or Airtel", ctx.Network)
		}
		if ctx.Direction == DirectionPayout && !rails.DirectMoMoPayoutContracted && !ctx.AllowUncontractedDirect {
			return WorkflowAggregatorPIN, nil
		}
		if ctx.Direction == DirectionCollection && !rails.DirectMoMoCollectionContracted && !ctx.AllowUncontractedDirect {
			return WorkflowAggregatorPIN, nil
		}
		return WorkflowDirectMoMo, nil
	case CapAggregatorPIN:
		return WorkflowAggregatorPIN, nil
	case CapMandateTelco:
		return WorkflowMandateTelco, nil
	default:
		return "", fmt.Errorf("payment: unknown capability %q", cap)
	}
}
