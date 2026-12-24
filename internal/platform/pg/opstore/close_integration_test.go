//go:build integration

package opstore_test

import (
	"context"
	"testing"
	"uuid"

	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/pgtest"
	"sautihealth.com/sauti/internal/responder"
)

func TestAssignmentReleaseAndCoordinatorClose(t *testing.T) {
	r := newDispatchRig(t)
	ctx := context.Background()
	vht := r.responder(t, responder.RoleVHT)
	tr := r.responder(t, responder.RoleTransporter)
	av := r.issue(t, r.incident, vht, responder.RoleVHT)
	at := r.issue(t, r.incident, tr, responder.RoleTransporter)
	if res, err := r.intake.AcceptAlert(ctx, av.AlertID, vht); err != nil || res.Result != dispatch.Accepted {
		t.Fatalf("vht accept: %+v %v", res, err)
	}
	if res, err := r.intake.AcceptAlert(ctx, at.AlertID, tr); err != nil || res.Result != dispatch.Accepted {
		t.Fatalf("transporter accept: %+v %v", res, err)
	}

	busy, err := r.dispatcher.BusyResponders(ctx)
	if err != nil || !busy[vht] || !busy[tr] {
		t.Fatalf("both responders should be busy: %v %v", busy, err)
	}

	intake := pgtest.Connect(t, r.c.DSN(pg.StoreOperational, "op_intake"))
	var state string
	if err := intake.QueryRow(ctx, `SELECT op.record_field_status($1, $2, 'arrived', '', 'fs-arr-vht')`,
		r.incident, vht).Scan(&state); err != nil {
		t.Fatalf("vht arrived: %v", err)
	}
	if err := intake.QueryRow(ctx, `SELECT op.record_field_status($1, $2, 'arrived', '', 'fs-arr-tr')`,
		r.incident, tr).Scan(&state); err != nil {
		t.Fatalf("transporter arrived: %v", err)
	}
	// T6 is responder.departed (incident transporting). The trigger releases
	// the VHT assignment on that event; the VHT does not record T6.
	if err := intake.QueryRow(ctx, `SELECT op.record_field_status($1, $2, 'departed', '', 'fs-dep-tr')`,
		r.incident, tr).Scan(&state); err != nil {
		t.Fatalf("transporter departed: %v", err)
	}

	busy, err = r.dispatcher.BusyResponders(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if busy[vht] {
		t.Fatal("VHT stayed busy after responder.departed (F-75)")
	}
	if !busy[tr] {
		t.Fatal("transporter left the busy set before at_facility")
	}

	snap, err := r.dispatcher.DispatchSnapshot(ctx, r.incident)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Assigned[responder.RoleVHT] != vht {
		t.Fatalf("released VHT dropped from Assigned: %+v", snap.Assigned)
	}

	if err := intake.QueryRow(ctx, `SELECT op.record_field_status($1, $2, 'at_facility', 'hc_1', 'fs-fac-tr')`,
		r.incident, tr).Scan(&state); err != nil {
		t.Fatalf("transporter at_facility: %v", err)
	}
	busy, err = r.dispatcher.BusyResponders(ctx)
	if err != nil || busy[tr] {
		t.Fatalf("transporter stayed busy after at_facility: %v %v", busy, err)
	}

	staff := uuid.NewV7()
	closed, err := r.console.ConsoleCloseIncident(ctx, r.incident, "completed", staff)
	if err != nil || closed != "closed" {
		t.Fatalf("close: %s %v", closed, err)
	}
	again, err := r.console.ConsoleCloseIncident(ctx, r.incident, "coordinator_closed", staff)
	if err != nil || again != "closed" {
		t.Fatalf("idempotent close: %s %v", again, err)
	}

	var unreleased int
	if err := r.c.Owner(t, pg.StoreOperational).QueryRow(ctx,
		`SELECT count(*) FROM op.assignments WHERE incident_id = $1 AND released_at IS NULL`, r.incident).Scan(&unreleased); err != nil {
		t.Fatal(err)
	}
	if unreleased != 0 {
		t.Fatalf("unreleased assignments after close: %d", unreleased)
	}
	r.noDrift(t)
}

func TestCoordinatorCloseStandsDownPendingAlerts(t *testing.T) {
	r := newDispatchRig(t)
	ctx := context.Background()
	vht := r.responder(t, responder.RoleVHT)
	_ = r.issue(t, r.incident, vht, responder.RoleVHT)
	staff := uuid.NewV7()
	state, err := r.console.ConsoleCloseIncident(ctx, r.incident, "coordinator_closed", staff)
	if err != nil || state != "closed" {
		t.Fatalf("close with pending alert: %s %v", state, err)
	}
	busy, err := r.dispatcher.BusyResponders(ctx)
	if err != nil || busy[vht] {
		t.Fatalf("pending-alert close left responder busy: %v %v", busy, err)
	}
}
