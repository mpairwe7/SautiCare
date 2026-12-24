package financing

import (
	"bytes"
	"errors"
	"fmt"
	"io"

	"go.yaml.in/yaml/v4"
)

// PaymentPlanning holds investor/collection planning assumptions. They are
// not dispatch runtime constants and they never charge callers (ADR-0048,
// ADR-0059).
type PaymentPlanning struct {
	Status                   string `yaml:"status"`
	Disclaimer               string `yaml:"disclaimer"`
	CollectionRuntime        bool   `yaml:"collection_runtime"`
	VATOnProviderFeeBps      int64  `yaml:"vat_on_provider_fee_bps"`
	SautiServiceVATBps       int64  `yaml:"sauti_service_vat_bps"`
	SautiServiceVATUpsideBps int64  `yaml:"sauti_service_vat_upside_bps"`
	URAPrivateRuling         string `yaml:"ura_private_ruling"`
	IRAClassification        string `yaml:"ira_classification"`
	FlutterwaveFeeBps        int64  `yaml:"-"`
	PesapalFeeBps            int64  `yaml:"-"`
	PINFailBps               int64  `yaml:"-"`
	MandateCompletionBps     int64  `yaml:"-"`
	MandateFeeBps            int64  `yaml:"-"`
	MandateCollectFailBps    int64  `yaml:"-"`
	SMSLinkFailBps           int64  `yaml:"-"`
	HybridMandateShareBps    int64  `yaml:"-"`
	HybridPINShareBps        int64  `yaml:"-"`
	TelcoDeductionWritten    bool   `yaml:"telco_deduction_written"`
	EgressHosts              []string
}

type planningFile struct {
	Status                   string `yaml:"status"`
	Disclaimer               string `yaml:"disclaimer"`
	CollectionRuntime        bool   `yaml:"collection_runtime"`
	DirectMoMoPayout         bool   `yaml:"direct_momo_payout_contracted"`
	DirectMoMoCollection     bool   `yaml:"direct_momo_collection_contracted"`
	TelcoDeductionWritten    bool   `yaml:"telco_deduction_written"`
	VATOnProviderFeeBps      int64  `yaml:"vat_on_provider_fee_bps"`
	SautiServiceVATBps       int64  `yaml:"sauti_service_vat_bps"`
	SautiServiceVATUpsideBps int64  `yaml:"sauti_service_vat_upside_bps"`
	URAPrivateRuling         string `yaml:"ura_private_ruling"`
	IRAClassification        string `yaml:"ira_classification"`
	DirectMoMo               struct {
		PayoutFeeUGX     int64 `yaml:"payout_fee_ugx"`
		CollectionFeeBps int64 `yaml:"collection_fee_bps"`
		PromptFailBps    int64 `yaml:"prompt_fail_bps"`
	} `yaml:"direct_momo"`
	Flutterwave struct {
		FeeBps int64 `yaml:"fee_bps"`
	} `yaml:"flutterwave"`
	Pesapal struct {
		FeeBps int64 `yaml:"fee_bps"`
	} `yaml:"pesapal"`
	Aggregator struct {
		PINFailBps      int64 `yaml:"pin_fail_bps"`
		PINFailLowBps   int64 `yaml:"pin_fail_low_bps"`
		PINFailHighBps  int64 `yaml:"pin_fail_high_bps"`
		ReminderThenPIN bool  `yaml:"reminder_then_pin"`
		AutoDebit       bool  `yaml:"auto_debit"`
	} `yaml:"aggregator"`
	Mandate struct {
		CompletionBps  int64 `yaml:"completion_bps"`
		FeeBps         int64 `yaml:"fee_bps"`
		CollectFailBps int64 `yaml:"collect_fail_bps"`
	} `yaml:"mandate"`
	Telco struct {
		SMSLinkFailBps        int64 `yaml:"sms_link_fail_bps"`
		WrittenAirtimeFailBps int64 `yaml:"written_airtime_fail_bps"`
		WrittenChurnBps       int64 `yaml:"written_churn_bps"`
	} `yaml:"telco"`
	Hybrid struct {
		MandateShareBps int64 `yaml:"mandate_share_bps"`
		PINShareBps     int64 `yaml:"pin_share_bps"`
	} `yaml:"hybrid"`
	EgressHosts []string `yaml:"egress_hosts"`
}

// ParsePaymentPlanning strictly decodes config/payment_rails.yaml for
// financing reports. Caller fees stay zero.
func ParsePaymentPlanning(data []byte) (PaymentPlanning, error) {
	var f planningFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return PaymentPlanning{}, errors.New("financing: empty payment planning file")
		}
		return PaymentPlanning{}, fmt.Errorf("financing: payment planning: %w", err)
	}
	p := PaymentPlanning{
		Status:                   f.Status,
		Disclaimer:               f.Disclaimer,
		CollectionRuntime:        f.CollectionRuntime,
		VATOnProviderFeeBps:      f.VATOnProviderFeeBps,
		SautiServiceVATBps:       f.SautiServiceVATBps,
		SautiServiceVATUpsideBps: f.SautiServiceVATUpsideBps,
		URAPrivateRuling:         f.URAPrivateRuling,
		IRAClassification:        f.IRAClassification,
		FlutterwaveFeeBps:        f.Flutterwave.FeeBps,
		PesapalFeeBps:            f.Pesapal.FeeBps,
		PINFailBps:               f.Aggregator.PINFailBps,
		MandateCompletionBps:     f.Mandate.CompletionBps,
		MandateFeeBps:            f.Mandate.FeeBps,
		MandateCollectFailBps:    f.Mandate.CollectFailBps,
		SMSLinkFailBps:           f.Telco.SMSLinkFailBps,
		HybridMandateShareBps:    f.Hybrid.MandateShareBps,
		HybridPINShareBps:        f.Hybrid.PINShareBps,
		TelcoDeductionWritten:    f.TelcoDeductionWritten,
		EgressHosts:              f.EgressHosts,
	}
	if err := p.Validate(); err != nil {
		return PaymentPlanning{}, err
	}
	return p, nil
}

// Validate keeps planning figures fail-closed: 18% VAT base case, PIN fail
// in the 30-40% band, and no collection runtime.
func (p PaymentPlanning) Validate() error {
	if p.CollectionRuntime {
		return errors.New("financing: collection runtime is off; callers are never charged")
	}
	ruling := p.URAPrivateRuling
	if ruling == "" {
		ruling = "pending"
	}
	if p.VATOnProviderFeeBps != 1800 && ruling == "pending" {
		return errors.New("financing: VAT on provider fees stays 18% until a URA ruling")
	}
	if p.SautiServiceVATBps == 0 && ruling == "pending" {
		return errors.New("financing: do not assume 0% VAT before a URA ruling")
	}
	if p.SautiServiceVATBps != 1800 && ruling == "pending" {
		return errors.New("financing: base-case VAT is 18% until a URA ruling")
	}
	if p.PINFailBps < 3000 || p.PINFailBps > 4000 {
		return errors.New("financing: PIN fail planning band is 30-40%")
	}
	if p.SMSLinkFailBps < 4000 {
		return errors.New("financing: SMS+link fail is at least 40%")
	}
	if p.IRAClassification == "" || p.IRAClassification == "insurance" {
		return errors.New("financing: IRA classification is a legal gate")
	}
	if len(p.EgressHosts) > 0 {
		return errors.New("financing: payment egress allowlist stays empty until contracts and the DPO sign it")
	}
	if p.HybridMandateShareBps < 0 || p.HybridPINShareBps < 0 || p.HybridMandateShareBps+p.HybridPINShareBps != 10000 {
		return errors.New("financing: hybrid shares must sum to 100%")
	}
	for _, bps := range []int64{
		p.VATOnProviderFeeBps, p.SautiServiceVATBps, p.SautiServiceVATUpsideBps,
		p.FlutterwaveFeeBps, p.PesapalFeeBps, p.PINFailBps, p.MandateCompletionBps,
		p.MandateFeeBps, p.MandateCollectFailBps, p.SMSLinkFailBps,
		p.HybridMandateShareBps, p.HybridPINShareBps,
	} {
		if bps < 0 || bps > 10000 {
			return errors.New("financing: planning rates must stay between 0 and 100%")
		}
	}
	return nil
}

func effectiveBps(fee, vat int64) int64 {
	return fee + fee*vat/10000
}

// BlendedCollectionFeeBps is a planning figure for a mandate+PIN mix.
func (p PaymentPlanning) BlendedCollectionFeeBps() int64 {
	pin := effectiveBps(p.FlutterwaveFeeBps, p.VATOnProviderFeeBps)
	// Mandate fee_bps is the planning effective rate (~1.18%).
	man := p.MandateFeeBps
	return (p.HybridMandateShareBps*man + p.HybridPINShareBps*pin) / 10000
}

// BlendedCollectionFailBps is a planning figure, not a dispatch SLA.
func (p PaymentPlanning) BlendedCollectionFailBps() int64 {
	return (p.HybridMandateShareBps*p.MandateCollectFailBps + p.HybridPINShareBps*p.PINFailBps) / 10000
}
