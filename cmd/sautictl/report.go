package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/financing"
	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/reporting"
)

type reportGates struct {
	Environment     string   `json:"environment"`
	Laboratory      bool     `json:"laboratory"`
	ProductionReady bool     `json:"production_ready"`
	ProtocolStatus  string   `json:"protocol_status"`
	GatedFlagsOn    []string `json:"gated_flags_on"`
	SpeechAssist    bool     `json:"speech_assist"`
}

func loadReportGates(configDir string) (reportGates, error) {
	cfg, err := config.Load(os.DirFS(configDir))
	if err != nil {
		return reportGates{}, err
	}
	senv := env.Default("SAUTI_ENV", "")
	g := cfg.StartGates()
	flags := g.GatedFlagsOn
	if flags == nil {
		flags = []string{}
	}
	return reportGates{
		Environment:     senv,
		Laboratory:      config.Laboratory(senv, g),
		ProductionReady: g.ProductionReady,
		ProtocolStatus:  g.ProtocolStatus,
		GatedFlagsOn:    flags,
		SpeechAssist:    g.SpeechAssist,
	}, nil
}

func cmdReport(ctx context.Context, args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: sautictl report moh-sp2|financing [flags]")
	}
	switch args[0] {
	case "moh-sp2":
		return cmdReportMoHSP2(ctx, args[1:], out)
	case "financing":
		return cmdReportFinancing(ctx, args[1:], out)
	default:
		return fmt.Errorf("unknown report %q (want moh-sp2 or financing)", args[0])
	}
}

type reportingWindow struct {
	fy       reporting.FY
	quarter  int
	records  []reporting.IncidentRecord
	controls []reporting.ControlEvent
	gaz      location.File
}

func loadReportingWindow(ctx context.Context, dsn, fyStr, quarterStr string, fullFY bool) (reportingWindow, error) {
	if dsn == "" {
		return reportingWindow{}, errors.New("--dsn (op_readonly) is required")
	}
	fy, err := reporting.ParseFY(fyStr)
	if err != nil {
		return reportingWindow{}, err
	}
	quarter, err := reporting.ParseQuarter(quarterStr)
	if err != nil {
		return reportingWindow{}, err
	}
	queryQuarter := quarter
	if fullFY {
		queryQuarter = 0
	}
	from, to, err := fy.Window(queryQuarter)
	if err != nil {
		return reportingWindow{}, err
	}
	pool, err := connectStore(ctx, dsn, "sautictl", 2)
	if err != nil {
		return reportingWindow{}, err
	}
	defer pool.Close()
	store := opstore.New(pool)
	recs, ctls, err := store.ReportingFacts(ctx, from, to)
	if err != nil {
		return reportingWindow{}, err
	}
	gaz, err := store.Snapshot(ctx)
	if err != nil && !errors.Is(err, opstore.ErrNoGazetteer) {
		return reportingWindow{}, err
	}
	if errors.Is(err, opstore.ErrNoGazetteer) {
		gaz = location.File{}
	}
	return reportingWindow{fy: fy, quarter: quarter, records: recs, controls: ctls, gaz: gaz}, nil
}

func cmdReportMoHSP2(ctx context.Context, args []string, out io.Writer) error {
	fs := flags("report moh-sp2")
	dsn := dsnFlag(fs, "operational store DSN as op_readonly")
	fyStr := fs.String("fy", "", "Uganda financial year, e.g. FY2026/27")
	quarterStr := fs.String("quarter", "", "optional Uganda FY quarter Q1-Q4")
	format := fs.String("format", "json", "output format: json or csv (DHIS2)")
	minCell := fs.Int("min-cell", reporting.DefaultMinCellSize, "small-cell disclosure suppression threshold")
	configDir := fs.String("config", "config", "configuration directory for the laboratory start gates")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *format != "json" && *format != "csv" {
		return fmt.Errorf("--format must be json or csv, got %q", *format)
	}
	if *minCell < reporting.DefaultMinCellSize {
		return fmt.Errorf("--min-cell must be at least %d, got %d", reporting.DefaultMinCellSize, *minCell)
	}
	win, err := loadReportingWindow(ctx, *dsn, *fyStr, *quarterStr, true)
	if err != nil {
		return err
	}
	rep, err := reporting.Build(win.records, win.controls, win.gaz, reporting.Options{
		FY: win.fy, Quarter: win.quarter, MinCellSize: *minCell, OutcomesRecorded: false,
	})
	if err != nil {
		return err
	}
	if *format == "csv" {
		return rep.WriteDHIS2CSV(out)
	}
	gates, err := loadReportGates(*configDir)
	if err != nil {
		return err
	}
	rep.Disclaimer = config.StampDisclaimer(rep.Disclaimer, gates.Environment, config.StartGates{
		ProtocolStatus:  gates.ProtocolStatus,
		ProductionReady: gates.ProductionReady,
		GatedFlagsOn:    gates.GatedFlagsOn,
		SpeechAssist:    gates.SpeechAssist,
	})
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(struct {
		reporting.Report
		reportGates
	}{Report: rep, reportGates: gates})
}

func cmdReportFinancing(ctx context.Context, args []string, out io.Writer) error {
	fs := flags("report financing")
	dsn := dsnFlag(fs, "operational store DSN as op_readonly")
	ratesFile := fs.String("rates", "config/cost_rates.yaml", "ungated operational cost rates file")
	fyStr := fs.String("fy", "", "Uganda financial year, e.g. FY2026/27")
	quarterStr := fs.String("quarter", "", "optional Uganda FY quarter Q1-Q4")
	format := fs.String("format", "json", "output format: json")
	months := fs.Int("months", 0, "active operating months in window (0 derives 12 for full FY, 3 for a quarter)")
	trained := fs.Int("trained", 0, "number of trained responders amortized in window")
	configDir := fs.String("config", "config", "configuration directory for the laboratory start gates")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *format != "json" {
		return fmt.Errorf("--format must be json, got %q", *format)
	}
	if *months < 0 {
		return fmt.Errorf("--months must be non-negative, got %d", *months)
	}
	if *trained < 0 {
		return fmt.Errorf("--trained must be non-negative, got %d", *trained)
	}
	if *dsn == "" {
		return errors.New("--dsn (op_readonly) is required")
	}
	rawRates, err := os.ReadFile(*ratesFile)
	if err != nil {
		return err
	}
	rates, err := financing.ParseCostRates(rawRates)
	if err != nil {
		return err
	}
	win, err := loadReportingWindow(ctx, *dsn, *fyStr, *quarterStr, false)
	if err != nil {
		return err
	}
	activeMonths := *months
	if activeMonths == 0 {
		if win.quarter == 0 {
			activeMonths = 12
		} else {
			activeMonths = 3
		}
	}
	inputs := make([]financing.IncidentCostInput, 0, len(win.records))
	for _, r := range win.records {
		if r.State == incident.StateMerged {
			continue
		}
		inputs = append(inputs, financing.IncidentCostInput{
			Category:            r.Category,
			AgeBand:             r.AgeBand,
			Severity:            r.Severity,
			DestinationFacility: r.DestinationFacility,
			FacilityOrgUnit:     r.FacilityOrgUnit,
			FacilityMFLCode:     r.FacilityMFLCode,
			TransportMode:       r.TransportMode,
			ArrivalGrade:        r.ArrivalGrade,
			RespondersByRole:    r.RespondersByRole,
			T1:                  r.T1,
			T5:                  r.T5,
			T7:                  r.T7,
		})
	}
	hta, err := financing.EvaluateUnitCosts(inputs, rates, activeMonths, *trained)
	if err != nil {
		return err
	}
	rbf, err := financing.BuildRBFClaimPack(inputs, win.gaz, win.fy, win.quarter)
	if err != nil {
		return err
	}
	gates, err := loadReportGates(*configDir)
	if err != nil {
		return err
	}
	hta.Disclaimer = config.StampDisclaimer(hta.Disclaimer, gates.Environment, config.StartGates{
		ProtocolStatus:  gates.ProtocolStatus,
		ProductionReady: gates.ProductionReady,
		GatedFlagsOn:    gates.GatedFlagsOn,
		SpeechAssist:    gates.SpeechAssist,
	})
	enc := json.NewEncoder(out)
	enc.SetIndent("", "  ")
	return enc.Encode(struct {
		HTA financing.HTAEvaluation `json:"hta"`
		RBF financing.RBFClaimPack  `json:"rbf"`
		reportGates
	}{HTA: hta, RBF: rbf, reportGates: gates})
}
