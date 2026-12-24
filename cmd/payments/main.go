// Command payments runs responder payouts. Lab and test use the in-memory
// simulator. Production refuses without OpenBao and live MoMo/Airtel
// credentials; this binary never fakes a production key provider.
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
	sim := payment.NewSimulator()
	p, err := sim.Disburse(payment.Payout{Reference: "LAB-PAY-1", ResponderID: "synthetic-responder", AmountUGX: 5000})
	if err != nil {
		return err
	}
	fmt.Printf("payments lab simulator recorded %s status=%s (no live provider)\n", p.Reference, p.Status)
	return nil
}
