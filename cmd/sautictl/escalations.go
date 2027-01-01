package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/intake"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
)

type escalationReason struct {
	Reason string `json:"reason"`
	Role   string `json:"role,omitempty"`
}

type escalationRow struct {
	Reference       string             `json:"reference"`
	Severity        string             `json:"severity"`
	Reasons         []escalationReason `json:"reasons"`
	OldestSeconds   int                `json:"oldest_seconds"`
	Rings           int                `json:"rings"`
	LastRingSeconds *int               `json:"last_ring_seconds"` // null: never rung
}

type taskRow struct {
	Reference  string `json:"reference"`
	Severity   string `json:"severity"`
	AgeSeconds int    `json:"age_seconds"`
}

// cmdEscalations lists, for the coordinator before the M5 console (F-08),
// the open incidents whose escalations nobody has acknowledged, every reason
// most urgent first, and the location call-back tasks. It prints references
// only: never a number or free text.
func cmdEscalations(ctx context.Context, args []string, out io.Writer) error {
	fs := flags("escalations")
	dsn := dsnFlag(fs, "operational store DSN (op_readonly)")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dsn == "" {
		return errors.New("--dsn or SAUTI_DSN is required")
	}
	pool, err := connectStore(ctx, *dsn, "sautictl", 2)
	if err != nil {
		return err
	}
	defer pool.Close()
	store := opstore.New(pool)
	open, err := store.OpenEscalations(ctx)
	if err != nil {
		return err
	}
	callbacks, err := store.LocationCallbacks(ctx)
	if err != nil {
		return err
	}
	report := struct {
		Escalations []escalationRow `json:"escalations"`
		Tasks       []taskRow       `json:"tasks"`
	}{Escalations: []escalationRow{}, Tasks: []taskRow{}}
	for _, e := range open {
		row := escalationRow{Reference: e.Reference.Spoken(), Severity: severityName(e.Severity), OldestSeconds: int(e.OldestSeconds), Rings: e.Rings}
		for i, r := range e.Reasons {
			row.Reasons = append(row.Reasons, escalationReason{Reason: r, Role: e.Roles[i]})
		}
		slices.SortStableFunc(row.Reasons, func(a, b escalationReason) int {
			return cmp.Compare(incident.ReasonRank(a.Reason), incident.ReasonRank(b.Reason))
		})
		if e.LastRingSeconds >= 0 {
			s := int(e.LastRingSeconds)
			row.LastRingSeconds = &s
		}
		report.Escalations = append(report.Escalations, row)
	}
	for _, c := range callbacks {
		report.Tasks = append(report.Tasks, taskRow{Reference: c.Reference.Spoken(), Severity: severityName(c.Severity), AgeSeconds: int(c.AgeSeconds)})
	}
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	}
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "ESCALATIONS NOT ACKNOWLEDGED: %d\n", len(report.Escalations))
	for _, e := range report.Escalations {
		last := "never rung"
		if e.LastRingSeconds != nil {
			last = "last ring " + secs(*e.LastRingSeconds) + " ago"
		}
		reasons := make([]string, len(e.Reasons))
		for i, r := range e.Reasons {
			reasons[i] = r.Reason
			if r.Role != "" {
				reasons[i] += " (" + r.Role + ")"
			}
		}
		fmt.Fprintf(w, "%s\t%s\toldest %s\trings %d\t%s\t%s\n", e.Reference, e.Severity, secs(e.OldestSeconds), e.Rings, last,
			strings.Join(reasons, ", "))
	}
	fmt.Fprintf(w, "LOCATION CALL-BACK TASKS: %d\n", len(report.Tasks))
	for _, t := range report.Tasks {
		fmt.Fprintf(w, "%s\t%s\topen %s\n", t.Reference, t.Severity, secs(t.AgeSeconds))
	}
	return w.Flush()
}

func severityName(s string) string {
	if s == "" {
		return "unclassified"
	}
	return s
}

func secs(n int) string { return (time.Duration(n) * time.Second).String() }

// cmdEscalateHandover recovers a hand-over escalation ivr-controller logged
// as lost ("ivr hand-over escalation lost", with the call ID and the reason):
// it records the same incident.escalated event, under the same key, through the single
// write path, so the coordinator line rings. A retry, or an escalation that
// was in fact written, is a no-op. It runs as op_ivr, the role that would
// have written it, on Sauti's servers.
func cmdEscalateHandover(ctx context.Context, args []string, out io.Writer) error {
	fs := flags("incident escalate-handover")
	dsn := dsnFlag(fs, "operational store DSN as op_ivr")
	callID := fs.String("call", "", "the call ID from the log line")
	reason := fs.String("reason", incident.ReasonVoiceHandedOver, "the reason from the log line")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dsn == "" || *callID == "" {
		return errors.New("--dsn (op_ivr) and --call are required")
	}
	if *reason != incident.ReasonVoiceHandedOver && *reason != incident.ReasonSilentCaller {
		return fmt.Errorf("--reason must be %s or %s", incident.ReasonVoiceHandedOver, incident.ReasonSilentCaller)
	}
	pool, err := connectStore(ctx, *dsn, "sautictl", 2)
	if err != nil {
		return err
	}
	defer pool.Close()
	store := opstore.New(pool)
	id, ok, err := store.IVRCallIncident(ctx, *callID)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("no voice session has that call ID: nothing to escalate (the call never opened an incident)")
	}
	payload, err := json.Marshal(map[string]string{"reason": *reason})
	if err != nil {
		return err
	}
	if _, err := store.Append(ctx, incident.AppendParams{IncidentID: id, Type: incident.EvEscalated, Payload: payload,
		ActorKind: incident.ActorSystem, IdemKey: intake.HandOverKey(*reason, *callID)}); err != nil {
		return err
	}
	fmt.Fprintf(out, "incident %s: %s escalation recorded (a repeat is a no-op); the coordinator line rings until acknowledged\n", id, *reason)
	return nil
}
