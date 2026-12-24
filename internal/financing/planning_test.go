package financing

import (
	"os"
	"testing"
	"time"

	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/reporting"
)

func TestPaymentPlanningAssumptionsStayOffRuntime(t *testing.T) {
	raw, err := os.ReadFile("../../config/payment_rails.yaml")
	if err != nil {
		t.Fatal(err)
	}
	p, err := ParsePaymentPlanning(raw)
	if err != nil {
		t.Fatal(err)
	}
	if p.CollectionRuntime || p.SautiServiceVATBps != 1800 || p.SautiServiceVATUpsideBps != 0 || p.URAPrivateRuling != "pending" {
		t.Fatalf("planning = %+v", p)
	}
	if p.MandateCompletionBps != 6500 || len(p.EgressHosts) != 0 || p.FlutterwaveFeeBps != 300 || p.PesapalFeeBps != 350 {
		t.Fatalf("planning figures drifted: %+v", p)
	}
	if p.BlendedCollectionFeeBps() < 180 || p.BlendedCollectionFeeBps() > 200 {
		t.Fatalf("blended fee bps = %d", p.BlendedCollectionFeeBps())
	}
	if p.BlendedCollectionFailBps() < 1500 || p.BlendedCollectionFailBps() > 1900 {
		t.Fatalf("blended fail bps = %d", p.BlendedCollectionFailBps())
	}

	ratesRaw, err := os.ReadFile("../../config/cost_rates.yaml")
	if err != nil {
		t.Fatal(err)
	}
	rates, err := ParseCostRates(ratesRaw)
	if err != nil {
		t.Fatal(err)
	}
	t1 := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	ev, err := EvaluateUnitCosts([]IncidentCostInput{{
		Category: "trauma", AgeBand: "age_18_59", Severity: incident.SevRed,
		TransportMode: reporting.TransportCommunity, RespondersByRole: map[string]int{"vht": 1}, T1: t1,
	}}, rates, 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	if ev.CallerFeeUGX != 0 {
		t.Fatalf("planning assumptions changed caller fee to %d", ev.CallerFeeUGX)
	}

	p.VATOnProviderFeeBps = 900
	if err := p.Validate(); err == nil {
		t.Fatal("9% provider VAT accepted while URA ruling is pending")
	}
	p.VATOnProviderFeeBps = 1800
	p.HybridMandateShareBps = 7500
	p.HybridPINShareBps = 3000
	if err := p.Validate(); err == nil {
		t.Fatal("hybrid shares totalling 105% accepted")
	}
	p.HybridMandateShareBps = 7000
	p.HybridPINShareBps = 3000
	p.MandateCollectFailBps = 20000
	if err := p.Validate(); err == nil {
		t.Fatal("150% mandate collect-fail planning rate accepted")
	}
	p.MandateCollectFailBps = 1100
	p.TelcoDeductionWritten = true
	p.SMSLinkFailBps = 3000
	if err := p.Validate(); err == nil {
		t.Fatal("SMS+link fail below 40% accepted after a written deduction")
	}
}
