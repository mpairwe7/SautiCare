//go:build integration

package opstore_test

import (
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"
	"uuid"

	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/platform/pg/pgtest"
	"sautihealth.com/sauti/internal/reporting"
)

func TestReportingFactsQuery(t *testing.T) {
	c := pgtest.Cluster(t)
	ctx := pgtest.Context(t)
	if _, _, err := loadGaz(t, c, gazYAML); err != nil {
		t.Fatal(err)
	}
	intake := storeAs(t, c, "op_intake")
	ro := storeAs(t, c, "op_readonly")

	ref, err := incident.NewReference(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	op, err := intake.OpenIncident(ctx, incident.OpenParams{
		Reference:         ref,
		Channel:           incident.ChannelUSSDAT,
		SessionID:         uuid.NewV7(),
		ProviderSessionID: "rep-sess-1",
		IdemKey:           "open-rep-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := intake.Append(ctx, incident.AppendParams{
		IncidentID: op.IncidentID, ExpectedVersion: 1, Type: incident.EvScreenAnswered,
		Payload:   json.RawMessage(`{"screen":3,"field":"category","value":"obstetric"}`),
		ActorKind: "caller", IdemKey: "s3",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := intake.Append(ctx, incident.AppendParams{
		IncidentID: op.IncidentID, ExpectedVersion: 2, Type: incident.EvScreenAnswered,
		Payload:   json.RawMessage(`{"screen":6,"field":"ward","value":"w01"}`),
		ActorKind: "caller", IdemKey: "s6",
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	recs, ctls, err := ro.ReportingFacts(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Category != "obstetric" || recs[0].Ward != "w01" {
		t.Fatalf("ReportingFacts = %+v", recs)
	}
	gaz, err := ro.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fyYear := now.In(reporting.UgandaEAT).Year()
	if now.In(reporting.UgandaEAT).Month() < time.July {
		fyYear--
	}
	rep, err := reporting.Build(recs, ctls, gaz, reporting.Options{FY: reporting.FY{StartYear: fyYear}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Caseload.Total != 1 || rep.MPDSR.ObstetricIncidents != 1 || !rep.ObservedOnly {
		t.Fatalf("report = %+v", rep)
	}
}
