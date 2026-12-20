//go:build integration

package opstore_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/pii"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/platform/pg/pgtest"
	"sautihealth.com/sauti/internal/responder"
)

func registerOne(t *testing.T, c *pgtest.TestCluster, ids crypto.Identifiers, role responder.Role) (*responder.Service, responder.Registered) {
	t.Helper()
	gazetteerVersion(t, c) // a responder registers at a stage of the gazetteer in force
	svc := responder.NewService(storeAs(t, c, "op_console"), ids)
	phone, err := pii.ParsePhone("0772000123")
	if err != nil {
		t.Fatal(err)
	}
	cert, ins := time.Now().Add(-time.Hour), time.Now().Add(30*24*time.Hour)
	reg, err := svc.Register(context.Background(), responder.RegisterCmd{Role: role, Name: pii.NewPersonName("Test Rider"),
		Phone: phone, Ward: "w01", Stage: "w01_stage", CertifiedAt: &cert, InsuredUntil: &ins, KitOK: true})
	if err != nil {
		t.Fatal(err)
	}
	return svc, reg
}

// A responder's name and number are sealed to their own row and found again
// only through the keyed phone hash; dispatch reads the registry without them.
func TestRegisterResponderSealsIdentifiers(t *testing.T) {
	c := pgtest.Cluster(t)
	ctx := context.Background()
	ids := identifiers(t)
	_, reg := registerOne(t, c, ids, responder.RoleTransporter)
	var nameCT, phoneCT []byte
	var nameKey, phoneKey string
	if err := c.Owner(t, pg.StoreOperational).QueryRow(ctx, "SELECT name_ct, name_key_id, phone_ct, phone_key_id FROM op.responders WHERE id = $1",
		reg.ID).Scan(&nameCT, &nameKey, &phoneCT, &phoneKey); err != nil {
		t.Fatal(err)
	}
	aad := crypto.AAD{Store: "operational", Table: "responders", Column: "phone", RowID: reg.ID.String()}
	if got, err := ids.Env.Open(ctx, crypto.Sealed{KeyID: phoneKey, Ciphertext: phoneCT}, aad); err != nil || string(got) != "+256772000123" {
		t.Fatalf("phone opens to %q, %v", got, err)
	}
	aad.Column = "name"
	if _, err := ids.Env.Open(ctx, crypto.Sealed{KeyID: nameKey, Ciphertext: phoneCT}, aad); err == nil {
		t.Fatal("phone ciphertext opened as the name")
	}
	dispatch := storeAs(t, c, "op_dispatch")
	rs, err := dispatch.Responders(ctx)
	if err != nil || len(rs) != 1 || rs[0].ID != reg.ID || rs[0].Role != responder.RoleTransporter || rs[0].Stage != "w01_stage" ||
		rs[0].Gates(time.Now()) != nil {
		t.Fatalf("registry as dispatch sees it: %+v %v", rs, err)
	}
	ph, _ := pii.ParsePhone("+256772000123")
	macs, _ := ids.PhoneLookupMACs(ctx, ph)
	if id, ok, err := storeAs(t, c, "op_intake").ResponderByPhone(ctx, macs); err != nil || !ok || id != reg.ID {
		t.Fatalf("lookup by phone: %v %v %v", id, ok, err)
	}
}

// Availability periods never overlap (WITHOUT OVERLAPS), last 8 hours on the
// database clock, renew by closing the open period, and end on "off".
func TestAvailabilityPeriods(t *testing.T) {
	c := pgtest.Cluster(t)
	ctx := context.Background()
	_, reg := registerOne(t, c, identifiers(t), responder.RoleVHT)
	intake := storeAs(t, c, "op_intake")
	p1, err := intake.SetAvailability(ctx, reg.ID, true, "ussd")
	if err != nil || p1.Until.Sub(p1.From) != responder.AvailabilityTTL {
		t.Fatalf("on: %+v %v", p1, err)
	}
	p2, err := intake.SetAvailability(ctx, reg.ID, true, "ussd")
	if err != nil || p2.From.Before(p1.From) || p2.Until.Sub(p2.From) != responder.AvailabilityTTL {
		t.Fatalf("renew: %+v %v", p2, err)
	}
	rs, _ := storeAs(t, c, "op_dispatch").Responders(ctx)
	if !rs[0].AvailableAt(time.Now()) {
		t.Fatal("not available after renewal")
	}
	if _, err := intake.SetAvailability(ctx, reg.ID, false, "ussd"); err != nil {
		t.Fatal(err)
	}
	rs, _ = storeAs(t, c, "op_dispatch").Responders(ctx)
	if rs[0].AvailableAt(time.Now().Add(time.Second)) {
		t.Fatal("still available after off")
	}
	owner := c.Owner(t, pg.StoreOperational)
	if _, err := owner.Exec(ctx, "INSERT INTO op.availability (responder_id, period, source) VALUES ($1, tstzrange(now() - interval '1 hour', now() + interval '1 hour'), 'console')",
		reg.ID); err == nil {
		t.Fatal("overlapping availability accepted")
	}
	var n int
	if err := owner.QueryRow(ctx, "SELECT count(*) FROM op.availability WHERE responder_id = $1", reg.ID).Scan(&n); err != nil || n != 2 {
		t.Fatalf("periods = %d, %v (first renewed, second closed)", n, err)
	}
}

// Only the console registers responders or changes their gates; runtime
// roles cannot write the registry directly, and the read-only verifier never
// sees identifiers.
func TestRegistryWritesAreConsoleOnly(t *testing.T) {
	c := pgtest.Cluster(t)
	ctx := context.Background()
	_, reg := registerOne(t, c, identifiers(t), responder.RoleVHT)
	if err := storeAs(t, c, "op_intake").SetGates(ctx, reg.ID, responder.Gates{KitOK: false}); err == nil {
		t.Fatal("op_intake changed gates")
	}
	if err := storeAs(t, c, "op_console").SetGates(ctx, reg.ID, responder.Gates{KitOK: false, Status: responder.StatusActive}); err != nil {
		t.Fatal(err)
	}
	for role, q := range map[string]string{
		"op_intake":   "UPDATE op.responders SET kit_ok = true",
		"op_dispatch": "DELETE FROM op.availability",
		"op_readonly": "SELECT phone_ct FROM op.responders",
	} {
		conn, err := pg.Connect(ctx, c.DSN(pg.StoreOperational, role), "test", 1)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Exec(ctx, q); err == nil {
			t.Errorf("%s: %s succeeded", role, q)
		}
		conn.Close()
	}
	_ = opstore.ErrNoGazetteer
}

func TestResponderQualificationsAndExpiryEnforcedInSQL(t *testing.T) {
	c := pgtest.Cluster(t)
	ctx := context.Background()
	_, reg := registerOne(t, c, identifiers(t), responder.RoleVHT)
	console := storeAs(t, c, "op_console")
	disp := storeAs(t, c, "op_dispatch")
	intake := storeAs(t, c, "op_intake")

	future := time.Now().Add(60 * 24 * time.Hour)
	q := responder.Qualifications{
		CertifiedUntil:   &future,
		Skills:           []string{"basic_first_aid", "newborn_warming"},
		ScopeOfPractice:  "community_first_responder_bls",
		CadreAffiliation: responder.CadreVHT,
	}
	if err := intake.SetQualifications(ctx, reg.ID, q); err == nil {
		t.Fatal("op_intake updated qualifications")
	}
	if err := disp.SetQualifications(ctx, reg.ID, q); err == nil {
		t.Fatal("op_dispatch updated qualifications")
	}
	if err := console.SetQualifications(ctx, reg.ID, q); err != nil {
		t.Fatal(err)
	}
	rs, err := disp.Responders(ctx)
	if err != nil || len(rs) != 1 || rs[0].CertifiedUntil == nil || rs[0].ScopeOfPractice != "community_first_responder_bls" ||
		rs[0].CadreAffiliation != responder.CadreVHT || len(rs[0].Skills) != 2 {
		t.Fatalf("responders after SetQualifications = %+v, err=%v", rs, err)
	}

	roConn, err := pg.Connect(ctx, c.DSN(pg.StoreOperational, "op_readonly"), "test", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer roConn.Close()
	var gotUntil time.Time
	var gotSkills []string
	var gotScope, gotCadre string
	if err := roConn.QueryRow(ctx,
		"SELECT certified_until, skills, scope_of_practice, cadre_affiliation FROM op.responders WHERE id = $1",
		reg.ID,
	).Scan(&gotUntil, &gotSkills, &gotScope, &gotCadre); err != nil {
		t.Fatalf("op_readonly qualification SELECT failed: %v", err)
	}
	if gotScope != "community_first_responder_bls" || gotCadre != string(responder.CadreVHT) || len(gotSkills) != 2 || gotUntil.IsZero() {
		t.Fatalf("op_readonly got until=%v skills=%v scope=%q cadre=%q", gotUntil, gotSkills, gotScope, gotCadre)
	}
	var leaked []byte
	if err := roConn.QueryRow(ctx, "SELECT phone_ct FROM op.responders WHERE id = $1", reg.ID).Scan(&leaked); err == nil {
		t.Fatal("op_readonly read phone_ct")
	}

	if _, err := c.Owner(t, pg.StoreOperational).Exec(ctx, "UPDATE op.responders SET scope_of_practice = 'vht_no_medication' WHERE id = $1", reg.ID); err == nil {
		t.Fatal("SQL allowed no_medication in scope_of_practice")
	}
	if err := console.SetQualifications(ctx, reg.ID, responder.Qualifications{
		ScopeOfPractice: "vht_no_medication",
	}); err == nil {
		t.Fatal("SetQualifications allowed no_medication")
	}
	if _, err := c.Owner(t, pg.StoreOperational).Exec(ctx,
		"SELECT op.set_responder_qualifications($1, NULL, ARRAY['basic_first_aid', NULL::text], 'community_first_responder_bls', 'vht')",
		reg.ID,
	); err == nil {
		t.Fatal("SQL allowed NULL element in skills")
	}
	if _, err := c.Owner(t, pg.StoreOperational).Exec(ctx,
		"SELECT op.set_responder_qualifications($1, NULL, ARRAY['basic_first_aid', 'basic_first_aid'], 'community_first_responder_bls', 'vht')",
		reg.ID,
	); err == nil {
		t.Fatal("SQL allowed duplicate skills")
	}
	if _, err := c.Owner(t, pg.StoreOperational).Exec(ctx,
		"UPDATE op.responders SET skills = ARRAY[NULL::text] WHERE id = $1", reg.ID,
	); err == nil {
		t.Fatal("table CHECK allowed NULL element in skills")
	}
	beforeStart := time.Now().Add(-2 * time.Hour)
	if _, err := c.Owner(t, pg.StoreOperational).Exec(ctx,
		"SELECT op.set_responder_qualifications($1, $2, ARRAY['basic_first_aid'], 'community_first_responder_bls', 'vht')",
		reg.ID, beforeStart,
	); err == nil {
		t.Fatal("SQL allowed certified_until <= certified_at")
	}

	if _, err := intake.SetAvailability(ctx, reg.ID, true, "ussd"); err != nil {
		t.Fatal(err)
	}
	expired := time.Now().Add(-time.Minute)
	if err := console.SetQualifications(ctx, reg.ID, responder.Qualifications{
		CertifiedUntil:   &expired,
		Skills:           []string{"basic_first_aid"},
		ScopeOfPractice:  "community_first_responder_bls",
		CadreAffiliation: responder.CadreVHT,
	}); err != nil {
		t.Fatal(err)
	}
	rs, _ = disp.Responders(ctx)
	if rs[0].Gates(time.Now()) == nil {
		t.Fatal("expired responder passed Go Gates")
	}
	var eligible bool
	if err := c.Owner(t, pg.StoreOperational).QueryRow(ctx, "SELECT op.responder_eligible_now($1)", reg.ID).Scan(&eligible); err != nil {
		t.Fatal(err)
	}
	if eligible {
		t.Fatal("expired responder passed SQL responder_eligible_now")
	}
	inc := dispatchedIncident(t, intake).IncidentID
	if _, err := disp.IssueAlert(ctx, dispatch.IssueParams{
		IncidentID: inc, ResponderID: reg.ID, Role: responder.RoleVHT,
		Ring: 1, Wave: 1, LogicVersion: dispatchLogic,
	}); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("op.issue_alert for expired responder = %v, want ErrIllegalTransition", err)
	}

	refreshedAt := time.Now()
	insUntil := refreshedAt.Add(30 * 24 * time.Hour)
	if err := console.SetGates(ctx, reg.ID, responder.Gates{
		CertifiedAt:  &refreshedAt,
		InsuredUntil: &insUntil,
		KitOK:        true,
		Status:       responder.StatusActive,
	}); err != nil {
		t.Fatalf("re-certification SetGates after expiry failed: %v", err)
	}
	if err := c.Owner(t, pg.StoreOperational).QueryRow(ctx, "SELECT op.responder_eligible_now($1)", reg.ID).Scan(&eligible); err != nil {
		t.Fatal(err)
	}
	if !eligible {
		t.Fatal("re-certified responder not eligible after SetGates cleared stale certified_until")
	}

	issued, err := disp.IssueAlert(ctx, dispatch.IssueParams{
		IncidentID: inc, ResponderID: reg.ID, Role: responder.RoleVHT,
		Ring: 1, Wave: 1, LogicVersion: dispatchLogic,
	})
	if err != nil {
		t.Fatalf("IssueAlert for eligible responder failed: %v", err)
	}
	expiredAfterIssue := time.Now().Add(-time.Second)
	pastCert := expiredAfterIssue.Add(-time.Hour)
	if err := console.SetGates(ctx, reg.ID, responder.Gates{
		CertifiedAt: &pastCert, InsuredUntil: &insUntil, KitOK: true, Status: responder.StatusActive,
	}); err != nil {
		t.Fatal(err)
	}
	if err := console.SetQualifications(ctx, reg.ID, responder.Qualifications{
		CertifiedUntil: &expiredAfterIssue, Skills: []string{"basic_first_aid"},
		ScopeOfPractice: "community_first_responder_bls", CadreAffiliation: responder.CadreVHT,
	}); err != nil {
		t.Fatal(err)
	}
	accExpired, err := intake.AcceptAlert(ctx, issued.AlertID, reg.ID)
	if err != nil || accExpired.Result != dispatch.Ineligible {
		t.Fatalf("AcceptAlert after certification expiry = %+v, err=%v; want Ineligible", accExpired, err)
	}

	futureCert := time.Now().Add(24 * time.Hour)
	if err := console.SetQualifications(ctx, reg.ID, responder.Qualifications{
		CertifiedUntil: &futureCert, Skills: []string{"basic_first_aid"},
		ScopeOfPractice: "community_first_responder_bls", CadreAffiliation: responder.CadreVHT,
	}); err != nil {
		t.Fatal(err)
	}
	accOK, err := intake.AcceptAlert(ctx, issued.AlertID, reg.ID)
	if err != nil || accOK.Result != dispatch.Accepted {
		t.Fatalf("AcceptAlert while eligible = %+v, err=%v; want Accepted", accOK, err)
	}
	if err := console.SetQualifications(ctx, reg.ID, responder.Qualifications{
		CertifiedUntil: &expiredAfterIssue, Skills: []string{"basic_first_aid"},
		ScopeOfPractice: "community_first_responder_bls", CadreAffiliation: responder.CadreVHT,
	}); err != nil {
		t.Fatal(err)
	}
	accRetry, err := intake.AcceptAlert(ctx, issued.AlertID, reg.ID)
	if err != nil || accRetry.Result != dispatch.Accepted {
		t.Fatalf("idempotent AcceptAlert retry after expiry = %+v, err=%v; want Accepted", accRetry, err)
	}
}
