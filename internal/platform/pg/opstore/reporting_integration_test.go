//go:build integration

package opstore_test

import (
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"
	"uuid"

	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/pii"
	"sautihealth.com/sauti/internal/platform/pg/pgtest"
	"sautihealth.com/sauti/internal/reporting"
	"sautihealth.com/sauti/internal/responder"
)

const gazV1WithOU = `
version: "test-v1-ou"
status: placeholder
wards:
  - {id: w01, name: {en: "Ward 1", lg: "Ward 1"}, centre: {lat: 0.3800, lon: 32.5560}, dhis2_orgunit_id: "OU_V1_W01"}
landmarks:
  - {id: w01_m, ward: w01, name: {en: "Market 1", lg: "Market 1"}, point: {lat: 0.3800, lon: 32.5560}, menu: 1}
stages:
  - {id: w01_stage, ward: w01, name: {en: "Stage 1", lg: "Stage 1"}, point: {lat: 0.3800, lon: 32.5560}}
`

const gazV2WithoutW01 = `
version: "test-v2-retired-w01"
status: placeholder
wards:
  - {id: w02, name: {en: "Ward 2", lg: "Ward 2"}, centre: {lat: 0.3880, lon: 32.5620}, dhis2_orgunit_id: "OU_V2_W02"}
landmarks:
  - {id: w02_m, ward: w02, name: {en: "Market 2", lg: "Market 2"}, point: {lat: 0.3880, lon: 32.5620}, menu: 1}
`

func TestReportingFactsQuery(t *testing.T) {
	c := pgtest.Cluster(t)
	ctx := pgtest.Context(t)
	if _, _, err := loadGaz(t, c, gazV1WithOU); err != nil {
		t.Fatal(err)
	}
	intake := storeAs(t, c, "op_intake")
	disp := storeAs(t, c, "op_dispatch")
	ro := storeAs(t, c, "op_readonly")

	svc := responder.NewService(storeAs(t, c, "op_console"), identifiers(t))
	phone, err := pii.ParsePhone("0772000199")
	if err != nil {
		t.Fatal(err)
	}
	cert, ins := time.Now().Add(-time.Hour), time.Now().Add(30*24*time.Hour)
	reg, err := svc.Register(ctx, responder.RegisterCmd{
		Role: responder.RoleVHT, Name: pii.NewPersonName("Report VHT"),
		Phone: phone, Ward: "w01", Stage: "w01_stage", CertifiedAt: &cert, InsuredUntil: &ins, KitOK: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := intake.SetAvailability(ctx, reg.ID, true, "ussd"); err != nil {
		t.Fatal(err)
	}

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
	if _, err := intake.Append(ctx, incident.AppendParams{
		IncidentID: op.IncidentID, ExpectedVersion: 3, Type: incident.EvClassified,
		Payload:   json.RawMessage(`{"severity":"red"}`),
		ActorKind: "system", LogicVersion: testLogic, IdemKey: "cls-1",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := intake.Append(ctx, incident.AppendParams{
		IncidentID: op.IncidentID, ExpectedVersion: 4, Type: incident.EvDispatchReady,
		Payload:   json.RawMessage(`{}`),
		ActorKind: "system", IdemKey: "dr-1",
	}); err != nil {
		t.Fatal(err)
	}
	issued, err := disp.IssueAlert(ctx, dispatch.IssueParams{
		IncidentID: op.IncidentID, ResponderID: reg.ID, Role: responder.RoleVHT,
		Ring: 1, Wave: 1, LogicVersion: dispatchLogic,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := intake.AcceptAlert(ctx, issued.AlertID, reg.ID); err != nil {
		t.Fatal(err)
	}

	if _, _, err := loadGaz(t, c, gazV2WithoutW01); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	recsBeforeArrival, _, err := ro.ReportingFacts(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(recsBeforeArrival) != 1 || recsBeforeArrival[0].WardOrgUnit != "OU_V1_W01" {
		t.Fatalf("historical WardOrgUnit after v2 load = %+v, want OU_V1_W01", recsBeforeArrival)
	}
	if len(recsBeforeArrival[0].RespondersByRole) != 0 {
		t.Fatalf("acceptance without arrival counted as attendance: %+v", recsBeforeArrival[0].RespondersByRole)
	}

	proj, err := ro.Projection(ctx, op.IncidentID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := intake.Append(ctx, incident.AppendParams{
		IncidentID: op.IncidentID, ExpectedVersion: proj.Version, Type: incident.EvArrived,
		Payload:   json.RawMessage(`{"role":"vht"}`),
		ActorKind: "responder", IdemKey: "arr-1",
	}); err != nil {
		t.Fatal(err)
	}

	recs, ctls, err := ro.ReportingFacts(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].RespondersByRole["vht"] != 1 || recs[0].RespondersByRole["transporter"] != 0 {
		t.Fatalf("observed arrival by role = %+v", recs[0].RespondersByRole)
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
	if rep.Caseload.Total != 1 || rep.MPDSR.ObstetricIncidents != 1 || !rep.ObservedOnly || rep.MPDSR.OutcomesAvailable {
		t.Fatalf("report = %+v", rep)
	}
}
