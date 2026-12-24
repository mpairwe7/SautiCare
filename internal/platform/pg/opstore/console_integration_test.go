//go:build integration

package opstore_test

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"testing"
	"time"
	"uuid"

	"sautihealth.com/sauti/internal/audit"
	"sautihealth.com/sauti/internal/consent"
	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/dsr"
	"sautihealth.com/sauti/internal/followup"
	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/pii"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/platform/pg/pgtest"
	"sautihealth.com/sauti/internal/responder"
)

func TestConsoleM5SecurityAndWorkflows(t *testing.T) {
	c := pgtest.Cluster(t)
	ctx := pgtest.Context(t)
	if _, _, err := loadGaz(t, c, gazV1WithOU); err != nil {
		t.Fatal(err)
	}
	intake := storeAs(t, c, "op_intake")
	console := storeAs(t, c, "op_console")
	relay := storeAs(t, c, "op_relay")
	ids := identifiers(t)
	staff := uuid.NewV7()

	phone, err := pii.ParsePhone("0772111222")
	if err != nil {
		t.Fatal(err)
	}
	sessID := uuid.NewV7()
	aad := crypto.AAD{Store: "operational", Table: "sessions", Column: "phone", RowID: sessID.String()}
	sealed, err := ids.SealPhone(ctx, phone, aad)
	if err != nil {
		t.Fatal(err)
	}
	mac, err := ids.PhoneMAC(ctx, phone)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := incident.NewReference(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := intake.OpenIncident(ctx, incident.OpenParams{
		Reference:         ref,
		Channel:           incident.ChannelUSSDAT,
		SessionID:         sessID,
		ProviderSessionID: "m5-sess-1",
		Phone:             sealed,
		PhoneMAC:          mac,
		IdemKey:           "m5-open-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	var count int
	err = pgtest.Connect(t, c.DSN(pg.StoreOperational, "op_console")).QueryRow(ctx, "SELECT count(*) FROM op.sessions").Scan(&count)
	if err == nil {
		t.Fatal("op_console must not have direct SELECT on op.sessions")
	}

	rev, err := console.ConsoleRevealCallerPhone(ctx, opened.IncidentID, "callback", staff)
	if err != nil {
		t.Fatalf("reveal caller phone: %v", err)
	}
	plain, err := ids.Env.Open(ctx, rev.Sealed, crypto.AAD{
		Store: "operational", Table: "sessions", Column: "phone", RowID: rev.SessionID.String(),
	})
	if err != nil {
		t.Fatalf("open revealed phone ciphertext: %v", err)
	}
	if string(plain) != phone.E164() {
		t.Fatalf("got phone %q, want %q", string(plain), phone.E164())
	}
	revLog, err := console.ConsoleListRevealLog(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(revLog) != 1 || revLog[0].Reason != "callback" || revLog[0].StaffID != staff {
		t.Fatalf("unexpected reveal log: %+v", revLog)
	}

	owner := c.Owner(t, pg.StoreOperational)
	if _, err := owner.Exec(ctx, "DELETE FROM op.reveal_log"); err == nil {
		t.Fatal("DELETE on op.reveal_log must fail")
	}

	snap, err := console.ConsoleBoardSnapshot(ctx, false, 100)
	if err != nil {
		t.Fatalf("board snapshot: %v", err)
	}
	if len(snap.Incidents) != 1 || snap.Cursor.Token() == "" {
		t.Fatalf("unexpected board snapshot: %+v", snap)
	}
	if _, err := console.ConsoleIncidentDetail(ctx, opened.IncidentID); err != nil {
		t.Fatalf("incident detail: %v", err)
	}
	if _, err := console.ConsoleGazetteerSnapshot(ctx); err != nil {
		t.Fatalf("gazetteer snapshot: %v", err)
	}

	if _, err := console.ConsoleRecordFollowUpAttempt(ctx, opened.IncidentID, followup.OutcomeCompleted, "ok", staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected consent-first rejection, got %v", err)
	}
	fu, err := console.ConsoleRecordFollowUpAttempt(ctx, opened.IncidentID, followup.OutcomeNoAnswer, "", staff)
	if err != nil || fu.AttemptCount != 1 || fu.Status != followup.StatusQueued {
		t.Fatalf("attempt 1 unexpected: %+v err=%v", fu, err)
	}
	_, _ = console.ConsoleRecordFollowUpAttempt(ctx, opened.IncidentID, followup.OutcomeNoAnswer, "", staff)
	fu, err = console.ConsoleRecordFollowUpAttempt(ctx, opened.IncidentID, followup.OutcomeNoAnswer, "", staff)
	if err != nil || fu.AttemptCount != 3 || fu.Status != followup.StatusUntraceable {
		t.Fatalf("attempt 3 expected untraceable: %+v err=%v", fu, err)
	}
	if _, err := console.ConsoleRecordFollowUpAttempt(ctx, opened.IncidentID, followup.OutcomeNoAnswer, "", staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected 4th attempt rejection after untraceable cap, got %v", err)
	}

	ref2, _ := incident.NewReference(rand.Reader)
	lateOpen, err := intake.OpenIncident(ctx, incident.OpenParams{
		Reference: ref2, Channel: incident.ChannelUSSDAT, SessionID: uuid.NewV7(),
		ProviderSessionID: "m5-sess-late", IdemKey: "m5-open-late",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "UPDATE op.incidents SET t1 = now() - interval '50 hours' WHERE id = $1", lateOpen.IncidentID.String()); err != nil {
		t.Fatal(err)
	}
	lateFU, err := console.ConsoleRecordFollowUpAttempt(ctx, lateOpen.IncidentID, followup.OutcomeReached, "", staff)
	if err != nil || !lateFU.LateContact || lateFU.Status != followup.StatusAwaiting {
		t.Fatalf("expected late_contact + awaiting_consent at 50h: %+v err=%v", lateFU, err)
	}
	if _, err := console.ConsoleSetFollowUpConsent(ctx, lateOpen.IncidentID, consent.StatusDeclined, "", staff); err != nil {
		t.Fatalf("decline consent failed: %v", err)
	}
	reconsented, err := console.ConsoleSetFollowUpConsent(ctx, lateOpen.IncidentID, consent.StatusConsented, "", staff)
	if err != nil || reconsented.Status != followup.StatusQueued {
		t.Fatalf("declined->consented expected queued status: %+v err=%v", reconsented, err)
	}
	lateFU, err = console.ConsoleRecordFollowUpAttempt(ctx, lateOpen.IncidentID, followup.OutcomeCompleted, "done", staff)
	if err != nil || lateFU.Status != followup.StatusCompleted {
		t.Fatalf("complete after consent failed: %+v err=%v", lateFU, err)
	}
	declinedDone, err := console.ConsoleSetFollowUpConsent(ctx, lateOpen.IncidentID, consent.StatusDeclined, "", staff)
	if err != nil || declinedDone.Status != followup.StatusCompleted {
		t.Fatalf("completed follow-up must remain completed on declined consent: %+v err=%v", declinedDone, err)
	}
	reconsentedDone, err := console.ConsoleSetFollowUpConsent(ctx, lateOpen.IncidentID, consent.StatusConsented, "", staff)
	if err != nil || reconsentedDone.Status != followup.StatusCompleted {
		t.Fatalf("completed follow-up must remain completed on re-consent: %+v err=%v", reconsentedDone, err)
	}
	if _, err := console.ConsoleRecordFollowUpAttempt(ctx, lateOpen.IncidentID, followup.OutcomeNoAnswer, "", staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected completed follow-up reopen rejection, got %v", err)
	}
	if _, err := console.ConsoleSetFollowUpConsent(ctx, lateOpen.IncidentID, consent.StatusWithdrawn, "", staff); err != nil {
		t.Fatalf("withdraw consent failed: %v", err)
	}
	if _, err := console.ConsoleSetFollowUpConsent(ctx, lateOpen.IncidentID, consent.StatusConsented, "", staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected withdrawn-is-terminal rejection, got %v", err)
	}

	refCap, _ := incident.NewReference(rand.Reader)
	capOpen, err := intake.OpenIncident(ctx, incident.OpenParams{
		Reference: refCap, Channel: incident.ChannelUSSDAT, SessionID: uuid.NewV7(),
		ProviderSessionID: "m5-sess-cap", IdemKey: "m5-open-cap",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := console.ConsoleRecordFollowUpAttempt(ctx, capOpen.IncidentID, followup.OutcomeNoAnswer, "", staff); err != nil {
		t.Fatal(err)
	}
	if _, err := console.ConsoleRecordFollowUpAttempt(ctx, capOpen.IncidentID, followup.OutcomeNoAnswer, "", staff); err != nil {
		t.Fatal(err)
	}
	capFU, err := console.ConsoleRecordFollowUpAttempt(ctx, capOpen.IncidentID, followup.OutcomeReached, "", staff)
	if err != nil || capFU.Status != followup.StatusUntraceable || capFU.AttemptCount != 3 || capFU.NextAttemptAt != nil {
		t.Fatalf("3rd attempt reached expected untraceable with nil next_attempt_at: %+v err=%v", capFU, err)
	}

	ref3, _ := incident.NewReference(rand.Reader)
	waiverOpen, err := intake.OpenIncident(ctx, incident.OpenParams{
		Reference: ref3, Channel: incident.ChannelUSSDAT, SessionID: uuid.NewV7(),
		ProviderSessionID: "m5-sess-waiver", IdemKey: "m5-open-waiver",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := console.ConsoleSetFollowUpConsent(ctx, waiverOpen.IncidentID, consent.StatusWaiver, consent.WaiverDeceased, staff); err != nil {
		t.Fatalf("set waiver failed: %v", err)
	}
	wfu, err := console.ConsoleRecordFollowUpAttempt(ctx, waiverOpen.IncidentID, followup.OutcomeNoAnswer, "", staff)
	if err != nil || wfu.ConsentStatus != consent.StatusWaiver || wfu.WaiverReason != consent.WaiverDeceased {
		t.Fatalf("waiver attempt failed: %+v err=%v", wfu, err)
	}

	if _, err := console.ConsoleCreateDSR(ctx, dsr.TypeReconsideration, &opened.IncidentID, "SUBJ-RECON-001", staff); err != nil {
		t.Fatalf("reconsideration DSR: %v", err)
	}
	d, err := console.ConsoleCreateDSR(ctx, dsr.TypeAccess, &opened.IncidentID, "SUBJ-001", staff)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.DueAt.Sub(d.ReceivedAt); got < 13*24*time.Hour || got > 15*24*time.Hour {
		t.Fatalf("DSR due window %v != ~14d", got)
	}
	if _, err := console.ConsoleAdvanceDSR(ctx, d.ID, dsr.StatusCompleted, "done", staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected illegal jump received->completed, got %v", err)
	}
	d, err = console.ConsoleAdvanceDSR(ctx, d.ID, dsr.StatusInProgress, "", staff)
	if err != nil {
		t.Fatal(err)
	}
	d, err = console.ConsoleAdvanceDSR(ctx, d.ID, dsr.StatusCompleted, "fulfilled", staff)
	if err != nil || d.ResolvedAt == nil {
		t.Fatalf("expected resolved DSR: %+v err=%v", d, err)
	}

	b, err := console.ConsoleRecordBreach(ctx, "BR-001", dsr.SeverityHigh, staff)
	if err != nil {
		t.Fatal(err)
	}
	if !b.DueImmediate.Equal(b.DetectedAt) || b.Due24h.Sub(b.DetectedAt) != 24*time.Hour || b.Due48h.Sub(b.DetectedAt) != 48*time.Hour ||
		b.Due72h.Sub(b.DetectedAt) != 72*time.Hour || b.Due7d.Sub(b.DetectedAt) != 7*24*time.Hour {
		t.Fatalf("unexpected breach timers: %+v", b)
	}
	if _, err := console.ConsoleUpdateBreachStage(ctx, b.ID, dsr.BreachNotifiedAuthority, "", "", staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected missing pdpo_form7_ref rejection, got %v", err)
	}
	if _, err := console.ConsoleUpdateBreachStage(ctx, b.ID, dsr.BreachNotifiedSubjects, "PDPO-F7-2026-009", dsr.DirectiveNotify, staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected notified_subjects before notified_authority rejection, got %v", err)
	}
	if _, err := pgtest.Connect(t, c.DSN(pg.StoreOperational, "op_console")).Exec(ctx, "SELECT op.update_breach_stage($1, 'closed', $2)", b.ID, staff); err == nil {
		t.Fatal("op_console must not execute legacy op.update_breach_stage")
	}
	b, err = console.ConsoleUpdateBreachStage(ctx, b.ID, dsr.BreachNotifiedAuthority, "PDPO-F7-2026-009", dsr.DirectivePendingPDPO, staff)
	if err != nil || b.NotifiedAuthorityAt == nil || b.PDPOForm7Ref != "PDPO-F7-2026-009" || b.SubjectNoticeDirective != dsr.DirectivePendingPDPO {
		t.Fatalf("breach notify authority failed: %+v err=%v", b, err)
	}
	if _, err := console.ConsoleUpdateBreachStage(ctx, b.ID, dsr.BreachOpen, "", "", staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected backward breach transition rejection, got %v", err)
	}
	if _, err := console.ConsoleUpdateBreachStage(ctx, b.ID, dsr.BreachClosed, "", dsr.DirectivePendingPDPO, staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected direct close rejection without directed_no_notify, got %v", err)
	}
	b, err = console.ConsoleUpdateBreachStage(ctx, b.ID, dsr.BreachClosed, "", dsr.DirectiveNoNotify, staff)
	if err != nil || b.ClosedAt == nil || b.NotifiedSubjectsAt != nil {
		t.Fatalf("direct close after PDPO no-notify directive failed: %+v err=%v", b, err)
	}
	legacyBreach, err := console.ConsoleRecordBreach(ctx, "BR-LEGACY", dsr.SeverityMedium, staff)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "UPDATE op.breach_register SET status = 'notified_subjects', notified_subjects_at = clock_timestamp() WHERE id = $1", legacyBreach.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := console.ConsoleUpdateBreachStage(ctx, legacyBreach.ID, dsr.BreachClosed, "PDPO-F7-LEG", dsr.DirectiveNotify, staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected legacy breach without notified_authority_at to reject close, got %v", err)
	}
	if _, err := pgtest.Connect(t, c.DSN(pg.StoreOperational, "op_console")).Exec(ctx,
		"SELECT op.reconcile_breach_authority_notice($1, $2, $3, $4)",
		legacyBreach.ID, "PDPO-F7-LEG", legacyBreach.DetectedAt, staff,
	); err != nil {
		t.Fatalf("reconcile_breach_authority_notice failed: %v", err)
	}
	legacyClosed, err := console.ConsoleUpdateBreachStage(ctx, legacyBreach.ID, dsr.BreachClosed, "", "", staff)
	if err != nil || legacyClosed.ClosedAt == nil || legacyClosed.NotifiedAuthorityAt == nil || legacyClosed.PDPOForm7Ref != "PDPO-F7-LEG" {
		t.Fatalf("reconciled legacy breach close failed: %+v err=%v", legacyClosed, err)
	}

	sessStore := storeAs(t, c, "op_session")
	sum := sha256.Sum256([]byte("secret-session-token"))
	exp := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	idleExp := time.Now().Add(30 * time.Minute).UTC().Truncate(time.Microsecond)
	if err := console.ConsoleUpsertSession(ctx, sum[:], opstore.ConsoleSession{
		StaffID: staff, Role: "coordinator", DisplayName: "Ada", ExpiresAt: exp, IdleExpiresAt: idleExp,
	}); err == nil {
		t.Fatal("op_console must not have EXECUTE on op.upsert_console_session_v2")
	}
	if _, err := sessStore.ConsoleListRevealLog(ctx, 1); err == nil {
		t.Fatal("op_session must not read op.reveal_log")
	}
	if err := sessStore.ConsoleUpsertSession(ctx, sum[:], opstore.ConsoleSession{
		StaffID: staff, Role: "coordinator", DisplayName: "Ada", Subject: "sub-ada", SID: "sid-1",
		DPoPJKT: "jkt-1", AuthTime: time.Now().UTC(), ACR: "aal2", AMR: []string{"pwd", "hwk"},
		ExpiresAt: exp, IdleExpiresAt: idleExp,
	}); err != nil {
		t.Fatal(err)
	}
	other := uuid.NewV7()
	if err := sessStore.ConsoleUpsertSession(ctx, sum[:], opstore.ConsoleSession{
		StaffID: other, Role: "dpo", DisplayName: "Bob", DPoPJKT: "jkt-2", ExpiresAt: exp.Add(time.Hour),
	}); !errors.Is(err, incident.ErrVersionConflict) {
		t.Fatalf("expected SA409 conflict on cross-staff session hash reuse, got %v", err)
	}
	gotNoTouch, ok, err := sessStore.ConsoleLookupSession(ctx, sum[:], false, 30*time.Minute)
	if err != nil || !ok || gotNoTouch.StaffID != staff || gotNoTouch.SID != "sid-1" || gotNoTouch.ACR != "aal2" || !gotNoTouch.IdleExpiresAt.Equal(idleExp) {
		t.Fatalf("passive session lookup mismatch: got=%+v ok=%v err=%v", gotNoTouch, ok, err)
	}
	gotTouch, ok, err := sessStore.ConsoleLookupSession(ctx, sum[:], true, 45*time.Minute)
	if err != nil || !ok || !gotTouch.IdleExpiresAt.After(idleExp) {
		t.Fatalf("sliding idle session lookup failed: got=%+v ok=%v err=%v", gotTouch, ok, err)
	}
	revoked, err := sessStore.ConsoleRevokeSessionsBySID(ctx, "sid-1")
	if err != nil || revoked != 1 {
		t.Fatalf("expected 1 revoked session by sid, got %d err=%v", revoked, err)
	}
	if _, ok, err := sessStore.ConsoleLookupSession(ctx, sum[:], false, 0); err != nil || ok {
		t.Fatalf("expected revoked session gone, got ok=%v err=%v", ok, err)
	}

	stHash := sha256.Sum256([]byte("oidc-state-1"))
	bindHash := sha256.Sum256([]byte("bind-cookie-1"))
	if err := sessStore.ConsolePutPendingAuth(ctx, stHash[:], opstore.ConsolePendingAuth{
		Nonce: "n1", Verifier: "v1", BindingHash: bindHash[:], ExpiresAt: time.Now().UTC().Add(5 * time.Minute),
	}, 100); err != nil {
		t.Fatal(err)
	}
	pa, ok, err := sessStore.ConsoleConsumePendingAuth(ctx, stHash[:])
	if err != nil || !ok || pa.Nonce != "n1" || pa.Verifier != "v1" {
		t.Fatalf("consume pending auth mismatch: %+v ok=%v err=%v", pa, ok, err)
	}
	if _, ok, err := sessStore.ConsoleConsumePendingAuth(ctx, stHash[:]); err != nil || ok {
		t.Fatalf("pending auth must be single-use, got ok=%v err=%v", ok, err)
	}
	if _, _, err := console.ConsoleApplyBackchannelLogout(ctx, "https://idp.example.ug", "jti-1", "sid-bcl", "", time.Now().UTC().Add(10*time.Minute)); err == nil {
		t.Fatal("op_console must not execute op.apply_console_backchannel_logout")
	}
	bclSum := sha256.Sum256([]byte("bcl-atomic-token"))
	if err := sessStore.ConsoleUpsertSession(ctx, bclSum[:], opstore.ConsoleSession{
		StaffID: staff, Role: "coordinator", DisplayName: "Ada", Subject: "sub-bcl", SID: "sid-bcl",
		ExpiresAt: exp, IdleExpiresAt: idleExp,
	}); err != nil {
		t.Fatal(err)
	}
	gotNoAuthTime, ok, err := sessStore.ConsoleLookupSession(ctx, bclSum[:], false, 0)
	if err != nil || !ok || !gotNoAuthTime.AuthTime.IsZero() {
		t.Fatalf("missing auth_time must remain zero, got auth_time=%v ok=%v err=%v", gotNoAuthTime.AuthTime, ok, err)
	}
	if recorded, revokedCount, err := sessStore.ConsoleApplyBackchannelLogout(ctx, "https://idp.example.ug", "jti-1", "sid-bcl", "", time.Now().UTC().Add(10*time.Minute)); err != nil || !recorded || revokedCount != 1 {
		t.Fatalf("atomic backchannel logout failed: recorded=%v revoked=%d err=%v", recorded, revokedCount, err)
	}
	if recorded, revokedCount, err := sessStore.ConsoleApplyBackchannelLogout(ctx, "https://idp.example.ug", "jti-1", "sid-bcl", "", time.Now().UTC().Add(10*time.Minute)); err != nil || recorded || revokedCount != 0 {
		t.Fatalf("replayed backchannel logout must return false: recorded=%v revoked=%d err=%v", recorded, revokedCount, err)
	}
	if err := console.ConsoleSplitIncidentChecked(ctx, opened.IncidentID, opened.IncidentID, -1, staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected negative expected_merge_seq rejection, got %v", err)
	}

	if _, err := owner.Exec(ctx, "DELETE FROM op.console_audit_events"); err == nil {
		t.Fatal("op.console_audit_events must reject DELETE")
	}
	rows, err := owner.Query(ctx, "SELECT id, payload::text, payload_salt, payload_sha256 FROM op.console_audit_events")
	if err != nil {
		t.Fatal(err)
	}
	auditHashes := map[string]string{}
	for rows.Next() {
		var id, payloadText, storedHash string
		var salt []byte
		if err := rows.Scan(&id, &payloadText, &salt, &storedHash); err != nil {
			t.Fatal(err)
		}
		h := sha256.New()
		h.Write(salt)
		h.Write([]byte(payloadText))
		want := hex.EncodeToString(h.Sum(nil))
		if want != storedHash {
			t.Fatalf("console_audit_events hash mismatch for %s: computed=%s stored=%s", id, want, storedHash)
		}
		auditHashes[id] = storedHash
	}
	rows.Close()
	if len(auditHashes) == 0 {
		t.Fatal("expected verifiable rows in op.console_audit_events")
	}

	batch, err := relay.Claim(ctx, audit.TopicAudit, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer batch.Abort(ctx)
	sawReveal := false
	matchedAudit := 0
	for _, row := range batch.Rows() {
		req, err := audit.ParseOutboxPayload(row)
		if err != nil {
			t.Fatalf("poison audit outbox row: %v", err)
		}
		if req.EventType == "privacy.phone_revealed" {
			sawReveal = true
		}
		if wantHash, ok := auditHashes[req.EntryID.String()]; ok {
			if hex.EncodeToString(req.PayloadSHA256[:]) != wantHash {
				t.Fatalf("outbox payload_sha256 %x != console_audit_events %s", req.PayloadSHA256, wantHash)
			}
			matchedAudit++
		}
	}
	if !sawReveal || matchedAudit == 0 {
		t.Fatalf("missing reveal or matched console_audit_events rows: sawReveal=%v matched=%d", sawReveal, matchedAudit)
	}

	if err := console.ConsoleAcknowledgeEscalation(ctx, opened.IncidentID, 999, staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected rejection for unrecorded escalation seq, got %v", err)
	}
	esc, err := intake.Append(ctx, incident.AppendParams{
		IncidentID: opened.IncidentID, ExpectedVersion: 1, Type: incident.EvEscalated,
		Payload: []byte(`{"reason":"manual_test"}`), ActorKind: "system", IdemKey: "esc-m5-test",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "INSERT INTO op.coordinator_calls (incident_id, acked_seq, calls, last_call_at) VALUES ($1, 0, 2, now())", opened.IncidentID.String()); err != nil {
		t.Fatal(err)
	}
	if err := console.ConsoleAcknowledgeEscalation(ctx, opened.IncidentID, esc.Event.Seq, staff); err != nil {
		t.Fatalf("ack real escalation: %v", err)
	}
	var lastCall *time.Time
	if err := owner.QueryRow(ctx, "SELECT last_call_at FROM op.coordinator_calls WHERE incident_id = $1", opened.IncidentID.String()).Scan(&lastCall); err != nil {
		t.Fatal(err)
	}
	if lastCall != nil {
		t.Fatalf("expected last_call_at cleared after console ack, got %v", lastCall)
	}
	det, err := console.ConsoleIncidentDetail(ctx, opened.IncidentID)
	if err != nil || det.Incident.UpdatedAt.IsZero() {
		t.Fatalf("expected non-zero UpdatedAt in detail, got %+v err=%v", det.Incident.UpdatedAt, err)
	}

	_, rA := registerOne(t, c, ids, "vht")
	_, rB := registerOne(t, c, ids, "vht")
	if _, err := console.ConsoleSetResponderAvailability(ctx, rA.ID, true, staff); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "INSERT INTO op.availability (responder_id, period, source) VALUES ($1, tstzrange(now() + interval '10 hours', now() + interval '18 hours', '[)'), 'console')", rA.ID.String()); err != nil {
		t.Fatal(err)
	}
	gotRA, err := console.ConsoleGetResponderByID(ctx, rA.ID)
	if err != nil || !gotRA.AvailableAt(time.Now().UTC()) {
		t.Fatalf("active shift masked by future shift: got=%+v err=%v", gotRA, err)
	}
	if err := console.ConsoleSetResponderGates(ctx, rA.ID, responder.Gates{KitOK: true, Status: responder.StatusActive}, staff); err != nil {
		t.Fatal(err)
	}
	if err := console.ConsoleSetResponderQualifications(ctx, rA.ID, responder.Qualifications{Skills: []string{"first_aid"}, ScopeOfPractice: "basic_first_aid", CadreAffiliation: "vht"}, staff); err != nil {
		t.Fatal(err)
	}
	if _, err := console.ConsoleSetResponderAvailability(ctx, rB.ID, true, staff); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "UPDATE op.availability SET period = tstzrange(lower(period), lower(period) + interval '10 hours', '[)') WHERE responder_id = $1", rB.ID.String()); err != nil {
		t.Fatal(err)
	}
	beforeCur, err := console.ConsoleBoardCursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := console.ConsoleSetResponderAvailability(ctx, rA.ID, false, staff); err != nil {
		t.Fatal(err)
	}
	afterCur, err := console.ConsoleBoardCursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !afterCur.AvailabilityAt.After(beforeCur.AvailabilityAt) || afterCur.Token() == beforeCur.Token() {
		t.Fatalf("availability cursor did not advance on shorten: before=%v after=%v", beforeCur.AvailabilityAt, afterCur.AvailabilityAt)
	}
	if _, err := owner.Exec(ctx, "UPDATE op.availability SET reminded_at = now() WHERE false"); err != nil {
		t.Fatal(err)
	}
	emptyCur, err := console.ConsoleBoardCursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !emptyCur.AvailabilityAt.Equal(afterCur.AvailabilityAt) {
		t.Fatalf("empty availability UPDATE advanced clock: before=%v after=%v", afterCur.AvailabilityAt, emptyCur.AvailabilityAt)
	}
	ro := storeAs(t, c, "op_readonly")
	if _, err := ro.ConsoleListRevealLog(ctx, 1); err == nil {
		t.Fatal("op_readonly must not have SELECT access to op.reveal_log")
	}
}
