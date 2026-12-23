// Command payments runs responder payouts. Lab and test use the in-memory
// simulator and the three payment rails. Production refuses without OpenBao
// and live MoMo/Airtel credentials; this binary never fakes a production
// key provider. Collection stays off: callers are never charged.
package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"sautihealth.com/sauti/internal/payment"
	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/logging"
)

func main() {
	log := slog.New(logging.NewHandler(os.Stderr, slog.LevelInfo))
	if err := run(); err != nil {
		log.Error("payments stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	senv, err := env.Environment()
	if err != nil {
		return err
	}
	if senv == "production" {
		return errors.New("payments: production requires OpenBao and live MoMo/Airtel credentials; refusing to start")
	}
	rails := payment.LabDefaults()
	if path := env.Default("SAUTI_PAYMENT_RAILS", ""); path != "" {
		loaded, lerr := payment.LoadRailsFile(path)
		if lerr != nil {
			return lerr
		}
		rails = loaded
	}
	if rails.CollectionRuntime {
		return errors.New("payments: collection runtime is off; callers are never charged")
	}
	if len(rails.EgressHosts) > 0 {
		return errors.New("payments: egress allowlist stays empty until contracts and the DPO sign it")
	}
	eng := payment.NewLabEngine()
	eng.Rails = rails

	payout, audit, err := eng.Execute(payment.Request{
		Reference: "LAB-PAY-1", Direction: payment.DirectionPayout, Network: payment.NetworkMTN,
		PartyID: "synthetic-responder", AmountUGX: 5000,
	})
	if err != nil {
		return err
	}
	fmt.Printf("payments lab direct_momo recorded %s status=%s workflow=%s (no live provider)\n", payout.Reference, payout.Status, payout.Workflow)

	eng.Provider.(*payment.Simulator).ForcePINFail(true)
	pin, _, err := eng.Execute(payment.Request{
		Reference: "LAB-PIN-1", Direction: payment.DirectionCollection, Capability: payment.CapAggregatorPIN,
		PartyID: "synthetic-payer", AmountUGX: 20000, LabCollection: true,
	})
	if err != nil {
		return err
	}
	fmt.Printf("payments lab aggregator_pin recorded %s status=%s reminder=%v auto_debit=%v\n", pin.Reference, pin.Status, pin.ReminderSent, rails.Aggregator.AutoDebit)

	man, _, err := eng.Execute(payment.Request{
		Reference: "LAB-MAN-1", Direction: payment.DirectionCollection, Capability: payment.CapMandateTelco,
		PartyID: "synthetic-payer", AmountUGX: 20000, LabCollection: true, MandateActive: false,
	})
	if err != nil {
		return err
	}
	fmt.Printf("payments lab mandate_telco recorded %s status=%s (SMS+link; no airtime deduction assumed)\n", man.Reference, man.Status)
	if audit.Reference == "" {
		return errors.New("payments: audit event missing reference")
	}
	return nil
}
