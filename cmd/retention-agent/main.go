// Command retention-agent applies the retention schedule. Lab mode evaluates
// holds and due dates. Production refuses crypto-shredding without OpenBao
// and the DPO control group.
package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/logging"
	"sautihealth.com/sauti/internal/retention"
)

func main() {
	log := slog.New(logging.NewHandler(os.Stderr, slog.LevelInfo))
	if err := run(); err != nil {
		log.Error("retention-agent stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	senv, err := env.Environment()
	if err != nil {
		return err
	}
	if senv == "production" {
		return errors.New("retention-agent: production crypto-shredding requires OpenBao and DPO control-group approval; refusing to start")
	}
	now := time.Now().UTC()
	items := []retention.Item{
		{ID: "lab-held-period", Hold: true, DestroyBy: now.Add(-time.Hour)},
		{ID: "lab-key-period", DestroyBy: now.Add(-time.Hour)},
	}
	got, log, err := retention.Apply(items, now)
	if err != nil {
		return err
	}
	path := os.Getenv("SAUTI_RETENTION_LOG")
	if path == "" {
		path = filepath.Join(os.TempDir(), "sauti-retention-lab.log")
	}
	if err := retention.AppendLog(path, log); err != nil {
		return err
	}
	fmt.Printf("retention-agent lab marked %d items; destruction log %s; no production key destroyed\n", len(got), path)
	return nil
}
