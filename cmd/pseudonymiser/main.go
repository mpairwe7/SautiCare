// Command pseudonymiser is the one-way research export. Lab mode writes
// synthetic consented records. Production refuses without OpenBao.
package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"

	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/logging"
	"sautihealth.com/sauti/internal/pseudonymiser"
)

func main() {
	log := slog.New(logging.NewHandler(os.Stderr, slog.LevelInfo))
	if err := run(); err != nil {
		log.Error("pseudonymiser stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	senv, err := env.Environment()
	if err != nil {
		return err
	}
	if senv == "production" {
		return errors.New("pseudonymiser: production requires OpenBao and a consent-gated live export; refusing to start")
	}
	meds, err := pseudonymiser.ExportMEDS([]pseudonymiser.Record{
		{StudyID: "SYN-1", Severity: "red", Ward: "w01", Consented: true, Phone: "0772000111", IncidentID: "synthetic-incident"},
		{StudyID: "SYN-2", Severity: "green", Ward: "w02", Consented: false},
		{StudyID: "SYN-3", Severity: "yellow", Ward: "w01", Consented: true},
	})
	if err != nil {
		return err
	}
	meds = pseudonymiser.ReplaySuppressions(meds, []string{"SYN-3"})
	fmt.Printf("pseudonymiser lab export wrote %d consented synthetic records after suppression replay\n", len(meds))
	return nil
}
