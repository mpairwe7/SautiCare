//go:build integration

package opstore_test

import (
	"context"
	"testing"

	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/field"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/responder"
)

func TestUSSDFieldStatusOrderAndCannotFind(t *testing.T) {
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

	if _, err := r.intake.RecordFieldStatus(ctx, r.incident, tr, field.Departed, "", "early-dep"); err == nil {
		t.Fatal("departed before arrived accepted")
	}
	if _, err := r.intake.RecordFieldStatus(ctx, r.incident, vht, field.Arrived, "", "vht-arr"); err != nil {
		t.Fatalf("vht arrived: %v", err)
	}
	if _, err := r.intake.RecordFieldStatus(ctx, r.incident, vht, field.Departed, "", "vht-dep"); err == nil {
		t.Fatal("VHT departed accepted")
	}
	if _, err := r.intake.RecordPendingTool2(ctx, r.incident, vht, "tourniquet", "bad-tool2"); err == nil {
		t.Fatal("invented Tool 2 code accepted")
	}
	if _, err := r.intake.RecordPendingTool2(ctx, r.incident, vht, "pending_tool2_outcome_1", "ok-tool2"); err != nil {
		t.Fatalf("pending tool2: %v", err)
	}
	if _, err := r.intake.RecordFieldException(ctx, r.incident, tr, "cannot_find", "cf-1"); err != nil {
		t.Fatalf("cannot_find: %v", err)
	}

	var flags []string
	if err := r.c.Owner(t, pg.StoreOperational).QueryRow(ctx, `SELECT flags FROM op.incidents WHERE id = $1`, r.incident).Scan(&flags); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"pending_tool2_outcome_1": false, "cannot_find": false}
	for _, f := range flags {
		if _, ok := want[f]; ok {
			want[f] = true
		}
	}
	for f, ok := range want {
		if !ok {
			t.Fatalf("missing flag %s in %v", f, flags)
		}
	}
	r.noDrift(t)
}
