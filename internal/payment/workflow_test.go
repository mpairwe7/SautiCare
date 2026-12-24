package payment

import (
	"errors"
	"math"
	"os"
	"testing"
	"time"
)

func TestLabDefaultsMatchRepositoryFile(t *testing.T) {
	raw, err := os.ReadFile("../../config/payment_rails.yaml")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ParseRails(raw)
	if err != nil {
		t.Fatal(err)
	}
	want := LabDefaults()
	if got.Flutterwave.FeeBps != want.Flutterwave.FeeBps || got.Pesapal.FeeBps != want.Pesapal.FeeBps {
		t.Fatalf("fee defaults drifted: file=%+v code=%+v", got, want)
	}
	if got.SautiServiceVATBps != 1800 || got.SautiServiceVATUpsideBps != 0 || got.CollectionRuntime || got.TelcoDeductionWritten {
		t.Fatalf("planning gates = %+v", got)
	}
	if got.Aggregator.AutoDebit || got.Aggregator.PINFailBps < 3000 || got.Telco.SMSLinkFailBps < 4000 {
		t.Fatalf("unsafe planning defaults: %+v", got)
	}
	if got.Mandate.CompletionBps != 6500 || len(got.EgressHosts) != 0 {
		t.Fatalf("mandate/egress defaults = %+v", got)
	}
}

func TestSelectPayoutAndCollectionRails(t *testing.T) {
	rails := LabDefaults()
	wf, err := Select(SelectContext{Direction: DirectionPayout, Network: NetworkMTN, AllowUncontractedDirect: true}, rails)
	if err != nil || wf != WorkflowDirectMoMo {
		t.Fatalf("lab payout = %s %v", wf, err)
	}
	wf, err = Select(SelectContext{Direction: DirectionPayout, Network: NetworkAirtel}, rails)
	if err != nil || wf != WorkflowAggregatorPIN {
		t.Fatalf("uncontracted live payout should fall back to aggregator, got %s %v", wf, err)
	}
	if _, err := Select(SelectContext{Direction: DirectionCollection}, rails); err == nil {
		t.Fatal("collection accepted on the dispatch runtime")
	}
	wf, err = Select(SelectContext{Direction: DirectionCollection, LabCollection: true, Capability: CapAggregatorPIN}, rails)
	if err != nil || wf != WorkflowAggregatorPIN {
		t.Fatalf("lab PIN collection = %s %v", wf, err)
	}
	wf, err = Select(SelectContext{Direction: DirectionCollection, LabCollection: true, MandateActive: true, Capability: CapMandateTelco}, rails)
	if err != nil || wf != WorkflowMandateTelco {
		t.Fatalf("lab mandate = %s %v", wf, err)
	}
}

func TestDirectMoMoPayoutPersistsBeforeProvider(t *testing.T) {
	led := NewMemoryLedger()
	sim := NewSimulator()
	eng := &Engine{Rails: LabDefaults(), Ledger: led, Provider: sim, LabDirect: true}
	rec, audit, err := eng.Execute(Request{
		Reference: "PAY-MTN-1", Direction: DirectionPayout, Network: NetworkMTN,
		PartyID: "synthetic-vht", AmountUGX: 5000,
	})
	if err != nil || rec.Status != StatusSucceeded || rec.Workflow != WorkflowDirectMoMo {
		t.Fatalf("direct payout: %+v %v", rec, err)
	}
	if audit.Reference != rec.Reference || looksLikePhone(audit.Reference) {
		t.Fatalf("audit = %+v", audit)
	}
	if _, ok := led.Get("PAY-MTN-1"); !ok {
		t.Fatal("reference was not persisted")
	}
	again, _, err := eng.Execute(Request{
		Reference: "PAY-MTN-1", Direction: DirectionPayout, Network: NetworkMTN,
		PartyID: "synthetic-vht", AmountUGX: 5000,
	})
	if err != nil || again.Status != StatusSucceeded {
		t.Fatalf("idempotent payout: %+v %v", again, err)
	}
	if sim.SubmitCalls != 1 {
		t.Fatalf("submit calls = %d, want 1", sim.SubmitCalls)
	}
}

func TestPersistFailureNeverCallsProvider(t *testing.T) {
	led := NewMemoryLedger()
	led.FailPersist(errors.New("store down"))
	sim := NewSimulator()
	eng := &Engine{Rails: LabDefaults(), Ledger: led, Provider: sim, LabDirect: true}
	if _, _, err := eng.Execute(Request{
		Reference: "PAY-FAILSTORE", Direction: DirectionPayout, PartyID: "synthetic-vht", AmountUGX: 5000,
	}); err == nil {
		t.Fatal("persist failure accepted")
	}
	if sim.SubmitCalls != 0 {
		t.Fatalf("provider called %d times after persist failure", sim.SubmitCalls)
	}
}

func TestPendingCrashBeforeSubmitQueriesThenSendsOnce(t *testing.T) {
	led := NewMemoryLedger()
	sim := NewSimulator()
	eng := &Engine{Rails: LabDefaults(), Ledger: led, Provider: sim, LabDirect: true}
	if err := led.Persist(Record{
		Reference: "PAY-CRASH-1", Direction: DirectionPayout, Workflow: WorkflowDirectMoMo,
		Network: NetworkMTN, PartyID: "synthetic-vht", AmountUGX: 5000, Status: StatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	rec, _, err := eng.Execute(Request{
		Reference: "PAY-CRASH-1", Direction: DirectionPayout, Network: NetworkMTN,
		PartyID: "synthetic-vht", AmountUGX: 5000,
	})
	if err != nil || rec.Status != StatusSucceeded {
		t.Fatalf("pending recovery: %+v %v", rec, err)
	}
	if sim.QueryCalls < 1 {
		t.Fatal("pending recovery did not query by reference first")
	}
	if sim.SubmitCalls != 1 {
		t.Fatalf("pending recovery submits=%d, want 1", sim.SubmitCalls)
	}

	led = NewMemoryLedger()
	sim = NewSimulator()
	eng = &Engine{Rails: LabDefaults(), Ledger: led, Provider: sim, LabDirect: true}
	if err := led.Persist(Record{
		Reference: "PAY-CRASH-2", Direction: DirectionPayout, Workflow: WorkflowDirectMoMo,
		Network: NetworkMTN, PartyID: "synthetic-vht", AmountUGX: 5000, Status: StatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	sim.byRef["PAY-CRASH-2"] = Record{Reference: "PAY-CRASH-2", PartyID: "synthetic-vht", AmountUGX: 5000, Status: StatusSucceeded}
	rec, _, err = eng.Execute(Request{
		Reference: "PAY-CRASH-2", Direction: DirectionPayout, Network: NetworkMTN,
		PartyID: "synthetic-vht", AmountUGX: 5000,
	})
	if err != nil || rec.Status != StatusSucceeded {
		t.Fatalf("pending already accepted: %+v %v", rec, err)
	}
	if sim.SubmitCalls != 0 {
		t.Fatalf("already-accepted pending re-sent: submits=%d", sim.SubmitCalls)
	}
}

func TestUnknownTimeoutQueriesByReference(t *testing.T) {
	eng := NewLabEngine()
	sim := eng.Provider.(*Simulator)
	sim.Force(StatusUnknown)
	rec, _, err := eng.Execute(Request{
		Reference: "PAY-UNK-2", Direction: DirectionPayout, Network: NetworkAirtel,
		PartyID: "synthetic-transporter", AmountUGX: 10000,
	})
	if err != nil || rec.Status != StatusSucceeded {
		t.Fatalf("unknown settled: %+v %v", rec, err)
	}
	if sim.SubmitCalls != 1 {
		t.Fatalf("timeout re-sent: submits=%d", sim.SubmitCalls)
	}
	if sim.QueryCalls < 1 {
		t.Fatal("unknown result was not queried by reference")
	}
}

func TestAggregatorPINFailureReminderNoAutoDebit(t *testing.T) {
	eng := NewLabEngine()
	sim := eng.Provider.(*Simulator)
	sim.ForcePINFail(true)
	rec, _, err := eng.Execute(Request{
		Reference: "COL-PIN-1", Direction: DirectionCollection, Capability: CapAggregatorPIN,
		PartyID: "synthetic-payer", AmountUGX: 20000, LabCollection: true,
	})
	if err != nil || rec.Status != StatusFailed || !rec.ReminderSent {
		t.Fatalf("PIN fail: %+v %v", rec, err)
	}
	if rec.Workflow != WorkflowAggregatorPIN {
		t.Fatalf("workflow = %s", rec.Workflow)
	}
	if eng.Rails.Aggregator.AutoDebit {
		t.Fatal("aggregator faked auto-debit")
	}
	sim.ForcePINFail(false)
	early, _, err := eng.Execute(Request{
		Reference: "COL-PIN-1", Direction: DirectionCollection, Capability: CapAggregatorPIN,
		PartyID: "synthetic-payer", AmountUGX: 20000, LabCollection: true,
	})
	if err != nil || early.Status != StatusFailed {
		t.Fatalf("PIN retry before the 5-minute wait: %+v %v", early, err)
	}
	if sim.SubmitCalls != 1 {
		t.Fatalf("PIN retry submitted before the schedule: submits=%d", sim.SubmitCalls)
	}
	now := rec.LastAttemptAt.Add(5 * time.Minute)
	eng.now = func() time.Time { return now }
	retry, _, err := eng.Execute(Request{
		Reference: "COL-PIN-1", Direction: DirectionCollection, Capability: CapAggregatorPIN,
		PartyID: "synthetic-payer", AmountUGX: 20000, LabCollection: true,
	})
	if err != nil || retry.Status != StatusSucceeded {
		t.Fatalf("PIN retry after reminder: %+v %v", retry, err)
	}
}

func TestMandateDropOffAndSMSLinkNoFakeDebit(t *testing.T) {
	eng := NewLabEngine()
	rec, _, err := eng.Execute(Request{
		Reference: "COL-MAN-1", Direction: DirectionCollection, Capability: CapMandateTelco,
		PartyID: "synthetic-payer", AmountUGX: 20000, LabCollection: true, MandateActive: false,
	})
	if err != nil || rec.Status != StatusFailed {
		t.Fatalf("incomplete mandate/SMS+link: %+v %v", rec, err)
	}
	ok, _, err := eng.Execute(Request{
		Reference: "COL-MAN-2", Direction: DirectionCollection, Capability: CapMandateTelco,
		PartyID: "synthetic-payer", AmountUGX: 20000, LabCollection: true, MandateActive: true,
	})
	if err != nil || ok.Status != StatusSucceeded {
		t.Fatalf("active mandate: %+v %v", ok, err)
	}
	eng.Provider.(*Simulator).ForceSMSLinkFail(true)
	still, _, err := eng.Execute(Request{
		Reference: "COL-MAN-3", Direction: DirectionCollection, Capability: CapMandateTelco,
		PartyID: "synthetic-payer", AmountUGX: 20000, LabCollection: true, MandateActive: true,
	})
	if err != nil || still.Status != StatusSucceeded {
		t.Fatalf("SMS-link fail leaked onto active mandate: %+v %v", still, err)
	}
	if TelcoFailBps(eng.Rails) < 4000 {
		t.Fatalf("telco fail without written deduction = %d", TelcoFailBps(eng.Rails))
	}
}

func TestFeeVATMathAndHybridPlanning(t *testing.T) {
	rails := LabDefaults()
	fw, err := QuotePercentFee(100000, rails.Flutterwave.FeeBps, rails.VATOnProviderFeeBps, WorkflowAggregatorPIN)
	if err != nil || fw.FeeUGX != 3000 || fw.VATUGX != 540 || fw.TotalCostUGX != 3540 || fw.EffectiveBps != 354 {
		t.Fatalf("flutterwave = %+v %v", fw, err)
	}
	pp, err := QuotePesapal(100000, rails)
	if err != nil || pp.FeeUGX != 3500 || pp.VATUGX != 630 || pp.TotalCostUGX != 4130 || pp.EffectiveBps != 413 {
		t.Fatalf("pesapal = %+v %v", pp, err)
	}
	direct, err := QuoteWorkflow(5000, WorkflowDirectMoMo, rails)
	if err != nil || direct.FeeUGX != 1000 || direct.VATUGX != 180 || direct.EffectiveBps != 2360 {
		t.Fatalf("direct fee = %+v %v", direct, err)
	}
	if _, err := QuoteFlatFee(1, math.MaxInt64, 1, WorkflowDirectMoMo); err == nil {
		t.Fatal("flat-fee overflow accepted")
	}
	man, err := QuoteWorkflow(100000, WorkflowMandateTelco, rails)
	if err != nil || man.TotalCostUGX != 1180 || man.EffectiveBps != 118 || man.FeeUGX != 1000 || man.VATUGX != 180 {
		t.Fatalf("mandate inclusive fee = %+v %v", man, err)
	}
	vat, err := ServiceVAT(100000, rails)
	if err != nil || vat != 18000 {
		t.Fatalf("service VAT = %d %v", vat, err)
	}
	zero := rails
	zero.SautiServiceVATBps = 0
	if _, err := ServiceVAT(100000, zero); err == nil {
		t.Fatal("0% service VAT accepted while URA ruling is pending")
	}
	partial := rails
	partial.SautiServiceVATBps = 900
	if _, err := ServiceVAT(100000, partial); err == nil {
		t.Fatal("9% service VAT accepted while URA ruling is pending")
	}
	blend, err := PlanHybrid(rails)
	if err != nil || !blend.PlanningOnly {
		t.Fatalf("hybrid: %+v %v", blend, err)
	}
	if blend.FeeBps < 180 || blend.FeeBps > 200 {
		t.Fatalf("hybrid fee bps = %d, want ~189", blend.FeeBps)
	}
	if blend.FailBps < 1500 || blend.FailBps > 1900 {
		t.Fatalf("hybrid fail bps = %d, want ~1820", blend.FailBps)
	}
}

func TestPayloadRejectsPhoneAndStaysMinimal(t *testing.T) {
	if err := ValidateRequest(Request{Reference: "PAY-1", PartyID: "0772123456", AmountUGX: 5000}); err == nil {
		t.Fatal("phone party id accepted")
	}
	rec := Record{Reference: "PAY-1", PartyID: "synthetic-vht", AmountUGX: 5000, Direction: DirectionPayout, Workflow: WorkflowDirectMoMo}
	p := MinimalPayload(rec)
	if p.Currency != "UGX" || p.PartyID != "synthetic-vht" || p.Reference != "PAY-1" {
		t.Fatalf("payload = %+v", p)
	}
}

func TestReconcileUpdatesOpenReference(t *testing.T) {
	eng := NewLabEngine()
	led := eng.Ledger
	if err := led.Persist(Record{Reference: "PAY-REC-1", Direction: DirectionPayout, Workflow: WorkflowDirectMoMo, PartyID: "synthetic-vht", AmountUGX: 5000, Status: StatusUnknown}); err != nil {
		t.Fatal(err)
	}
	sim := eng.Provider.(*Simulator)
	sim.byRef["PAY-REC-1"] = Record{Reference: "PAY-REC-1", PartyID: "synthetic-vht", AmountUGX: 5000, Status: StatusUnknown}
	disc, err := eng.Reconcile()
	if err != nil {
		t.Fatal(err)
	}
	got, ok := led.Get("PAY-REC-1")
	if !ok || got.Status != StatusSucceeded {
		t.Fatalf("reconcile = %+v disc=%+v", got, disc)
	}
}

func TestPINAndMandatePersistFailureNeverCallsProvider(t *testing.T) {
	for _, req := range []Request{
		{Reference: "COL-PIN-STORE", Direction: DirectionCollection, Capability: CapAggregatorPIN, PartyID: "synthetic-payer", AmountUGX: 20000, LabCollection: true},
		{Reference: "COL-MAN-STORE", Direction: DirectionCollection, Capability: CapMandateTelco, PartyID: "synthetic-payer", AmountUGX: 20000, LabCollection: true, MandateActive: true},
	} {
		led := NewMemoryLedger()
		led.FailPersist(errors.New("store down"))
		sim := NewSimulator()
		eng := &Engine{Rails: LabDefaults(), Ledger: led, Provider: sim, LabDirect: true}
		if _, _, err := eng.Execute(req); err == nil {
			t.Fatalf("persist failure accepted for %s", req.Reference)
		}
		if sim.SubmitCalls != 0 {
			t.Fatalf("%s provider called after persist failure", req.Reference)
		}
	}
}

func TestCollectionRuntimeStaysOff(t *testing.T) {
	eng := NewLabEngine()
	if _, _, err := eng.Execute(Request{
		Reference: "COL-OFF", Direction: DirectionCollection, PartyID: "synthetic-payer", AmountUGX: 1000,
	}); err == nil {
		t.Fatal("runtime collection accepted")
	}
}

func TestRailsRejectSilentZeroVATAndFakeAutoDebit(t *testing.T) {
	r := LabDefaults()
	r.SautiServiceVATBps = 0
	if err := r.Validate(); err == nil {
		t.Fatal("zero VAT accepted")
	}
	r = LabDefaults()
	r.Aggregator.AutoDebit = true
	if err := r.Validate(); err == nil {
		t.Fatal("fake auto-debit accepted")
	}
	r = LabDefaults()
	r.Aggregator.PINFailBps = 600
	if err := r.Validate(); err == nil {
		t.Fatal("6% PIN fail accepted")
	}
	r = LabDefaults()
	r.EgressHosts = []string{"api.flutterwave.com"}
	if err := r.Validate(); err == nil {
		t.Fatal("non-empty payment egress allowlist accepted")
	}
	r = LabDefaults()
	r.SautiServiceVATBps = 900
	if err := r.Validate(); err == nil {
		t.Fatal("9% service VAT accepted while URA ruling is pending")
	}
	r = LabDefaults()
	r.URAPrivateRuling = ""
	if err := r.Validate(); err == nil {
		t.Fatal("missing URA ruling accepted")
	}
	r = LabDefaults()
	r.Telco.SMSLinkFailBps = 14000
	if err := r.Validate(); err == nil {
		t.Fatal("140% SMS-link fail accepted")
	}
	r = LabDefaults()
	r.Mandate.CollectFailBps = 20000
	if err := r.Validate(); err == nil {
		t.Fatal("200% mandate collect fail accepted")
	}
}

func TestExistingReferenceRejectsChangedPayment(t *testing.T) {
	eng := NewLabEngine()
	sim := eng.Provider.(*Simulator)
	sim.Force(StatusFailed)
	if _, _, err := eng.Execute(Request{
		Reference: "PAY-A", Direction: DirectionPayout, Network: NetworkMTN,
		PartyID: "synthetic-a", AmountUGX: 5000,
	}); err != nil {
		t.Fatal(err)
	}
	sim.Force("")
	if _, _, err := eng.Execute(Request{
		Reference: "PAY-A", Direction: DirectionPayout, Network: NetworkMTN,
		PartyID: "synthetic-b", AmountUGX: 10000,
	}); err == nil {
		t.Fatal("changed party/amount accepted for stored reference")
	}
	got, ok := eng.Ledger.Get("PAY-A")
	if !ok || got.PartyID != "synthetic-a" || got.AmountUGX != 5000 {
		t.Fatalf("stored payment mutated: %+v", got)
	}
	if _, _, err := eng.Execute(Request{
		Reference: "PAY-A", Direction: DirectionPayout, Network: NetworkAirtel,
		PartyID: "synthetic-a", AmountUGX: 5000,
	}); err == nil {
		t.Fatal("changed network accepted for stored reference")
	}
	got, _ = eng.Ledger.Get("PAY-A")
	if got.Network != NetworkMTN {
		t.Fatalf("stored network mutated: %+v", got)
	}
	if _, _, err := eng.Execute(Request{
		Reference: "PAY-A", Direction: DirectionPayout,
		PartyID: "synthetic-a", AmountUGX: 5000,
	}); err == nil {
		t.Fatal("empty network retry accepted for stored MTN reference")
	}
	got, _ = eng.Ledger.Get("PAY-A")
	if got.Network != NetworkMTN {
		t.Fatalf("empty retry mutated stored network: %+v", got)
	}
}

type queryFailOnce struct {
	inner *Simulator
	fail  bool
}

func (q *queryFailOnce) Submit(req Request) (Status, error) { return q.inner.Submit(req) }
func (q *queryFailOnce) Query(ref string) (Status, error) {
	if q.fail {
		q.fail = false
		return "", errors.New("transient query")
	}
	return q.inner.Query(ref)
}

func TestPendingQueryErrorKeepsFirstSubmitPath(t *testing.T) {
	led := NewMemoryLedger()
	sim := NewSimulator()
	prov := &queryFailOnce{inner: sim, fail: true}
	eng := &Engine{Rails: LabDefaults(), Ledger: led, Provider: prov, LabDirect: true}
	if err := led.Persist(Record{
		Reference: "PAY-PEND", Direction: DirectionPayout, Workflow: WorkflowDirectMoMo,
		Network: NetworkMTN, PartyID: "synthetic-vht", AmountUGX: 5000, Status: StatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := eng.Execute(Request{
		Reference: "PAY-PEND", Direction: DirectionPayout, Network: NetworkMTN,
		PartyID: "synthetic-vht", AmountUGX: 5000,
	}); err == nil {
		t.Fatal("transient query error accepted")
	}
	got, _ := led.Get("PAY-PEND")
	if got.Status != StatusPending || got.Attempts != 0 {
		t.Fatalf("pending recovery lost first-submit path: %+v", got)
	}
	rec, _, err := eng.Execute(Request{
		Reference: "PAY-PEND", Direction: DirectionPayout, Network: NetworkMTN,
		PartyID: "synthetic-vht", AmountUGX: 5000,
	})
	if err != nil || rec.Status != StatusSucceeded {
		t.Fatalf("recovery after transient query: %+v %v", rec, err)
	}
	if sim.SubmitCalls != 1 {
		t.Fatalf("submits=%d, want 1", sim.SubmitCalls)
	}
}

func TestPendingRecoveryRecordsProviderAttempt(t *testing.T) {
	led := NewMemoryLedger()
	sim := NewSimulator()
	eng := &Engine{Rails: LabDefaults(), Ledger: led, Provider: sim, LabDirect: true}
	if err := led.Persist(Record{
		Reference: "PAY-PEND-FAIL", Direction: DirectionPayout, Workflow: WorkflowDirectMoMo,
		Network: NetworkMTN, PartyID: "synthetic-vht", AmountUGX: 5000, Status: StatusPending,
	}); err != nil {
		t.Fatal(err)
	}
	sim.byRef["PAY-PEND-FAIL"] = Record{
		Reference: "PAY-PEND-FAIL", PartyID: "synthetic-vht", AmountUGX: 5000, Status: StatusFailed, Attempts: 1,
	}
	rec, _, err := eng.Execute(Request{
		Reference: "PAY-PEND-FAIL", Direction: DirectionPayout, Network: NetworkMTN,
		PartyID: "synthetic-vht", AmountUGX: 5000,
	})
	if err != nil || rec.Status != StatusFailed || rec.Attempts != 1 || rec.ManualQueue {
		t.Fatalf("pending recovery skipped the first failed attempt: %+v %v", rec, err)
	}
}

type submitErrorOnce struct {
	inner *Simulator
	fail  bool
}

func (s *submitErrorOnce) Submit(req Request) (Status, error) {
	if s.fail {
		s.fail = false
		return "", errors.New("provider rejected before accept")
	}
	return s.inner.Submit(req)
}

func (s *submitErrorOnce) Query(ref string) (Status, error) {
	return s.inner.Query(ref)
}

func TestSubmitErrorThenUnknownReferenceRecovers(t *testing.T) {
	sim := NewSimulator()
	prov := &submitErrorOnce{inner: sim, fail: true}
	eng := &Engine{Rails: LabDefaults(), Ledger: NewMemoryLedger(), Provider: prov, LabDirect: true}
	req := Request{
		Reference: "PAY-NOREC", Direction: DirectionPayout, Network: NetworkMTN,
		PartyID: "synthetic-vht", AmountUGX: 5000,
	}
	if _, _, err := eng.Execute(req); err == nil {
		t.Fatal("submit error accepted")
	}
	got, ok := eng.Ledger.Get("PAY-NOREC")
	if !ok || got.Status != StatusUnknown || got.Attempts != 1 {
		t.Fatalf("after submit error: %+v", got)
	}
	if sim.SubmitCalls != 0 {
		t.Fatalf("failed submit stored a provider record: submits=%d", sim.SubmitCalls)
	}
	rec, _, err := eng.Execute(req)
	if err != nil || rec.Status != StatusSucceeded {
		t.Fatalf("recovery after missing provider record: %+v %v", rec, err)
	}
	if sim.SubmitCalls != 1 {
		t.Fatalf("recovery submits=%d, want 1", sim.SubmitCalls)
	}
}
