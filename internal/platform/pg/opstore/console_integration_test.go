//go:build integration

package opstore_test

import (
	"crypto/rand"
	"crypto/sha256"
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

	// op_console must NOT be able to SELECT op.sessions directly.
	var count int
	err = pgtest.Connect(t, c.DSN(pg.StoreOperational, "op_console")).QueryRow(ctx, "SELECT count(*) FROM op.sessions").Scan(&count)
	if err == nil {
		t.Fatal("op_console must not have direct SELECT on op.sessions")
	}

	// Audited phone reveal writes op.reveal_log and valid op.outbox entry atomically.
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

	// op.reveal_log is append-only (UPDATE/DELETE must fail with SA403).
	owner := c.Owner(t, pg.StoreOperational)
	if _, err := owner.Exec(ctx, "DELETE FROM op.reveal_log"); err == nil {
		t.Fatal("DELETE on op.reveal_log must fail")
	}

	// Board snapshot and incident detail succeed under op_console (including alerts.ring/wave).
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

	// Follow-up consent-first ordering, 3-attempt untraceable, and terminal withdrawal.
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

	// Late contact flag past 48h (50h Scenario 17), consent-first completion, and terminal withdrawal.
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

	// Third attempt with 'reached' resolves to untraceable and clears next_attempt_at.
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

	// Waiver record permits non-completing follow-up attempts (T05).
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

	// DSR 14-day clock (R13) and transitions.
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

	// Breach register 24h/48h/72h/7d timers (R12) and forward-only progression.
	b, err := console.ConsoleRecordBreach(ctx, "BR-001", dsr.SeverityHigh, staff)
	if err != nil {
		t.Fatal(err)
	}
	if b.Due24h.Sub(b.DetectedAt) != 24*time.Hour || b.Due48h.Sub(b.DetectedAt) != 48*time.Hour ||
		b.Due72h.Sub(b.DetectedAt) != 72*time.Hour || b.Due7d.Sub(b.DetectedAt) != 7*24*time.Hour {
		t.Fatalf("unexpected breach timers: %+v", b)
	}
	b, err = console.ConsoleUpdateBreachStage(ctx, b.ID, dsr.BreachContained, staff)
	if err != nil || b.ContainedAt == nil {
		t.Fatalf("breach contain failed: %+v err=%v", b, err)
	}
	if _, err := console.ConsoleUpdateBreachStage(ctx, b.ID, dsr.BreachOpen, staff); !errors.Is(err, incident.ErrIllegalTransition) {
		t.Fatalf("expected backward breach transition rejection, got %v", err)
	}

	// Console session lifecycle (and cross-staff overwrite guard).
	sum := sha256.Sum256([]byte("secret-session-token"))
	exp := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	if err := console.ConsoleUpsertSession(ctx, sum[:], opstore.ConsoleSession{
		StaffID: staff, Role: "coordinator", DisplayName: "Ada", DPoPJKT: "jkt-1", ExpiresAt: exp,
	}); err != nil {
		t.Fatal(err)
	}
	other := uuid.NewV7()
	if err := console.ConsoleUpsertSession(ctx, sum[:], opstore.ConsoleSession{
		StaffID: other, Role: "dpo", DisplayName: "Bob", DPoPJKT: "jkt-2", ExpiresAt: exp.Add(time.Hour),
	}); !errors.Is(err, incident.ErrVersionConflict) {
		t.Fatalf("expected SA409 conflict on cross-staff session hash reuse, got %v", err)
	}
	got, ok, err := console.ConsoleLookupSession(ctx, sum[:])
	if err != nil || !ok || got.StaffID != staff || got.Role != "coordinator" || got.DPoPJKT != "jkt-1" {
		t.Fatalf("session lookup mismatch: got=%+v ok=%v err=%v", got, ok, err)
	}
	if err := console.ConsoleDeleteSession(ctx, sum[:]); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := console.ConsoleLookupSession(ctx, sum[:]); err != nil || ok {
		t.Fatalf("expected deleted session, got ok=%v err=%v", ok, err)
	}

	// Every op.outbox audit row created by M5 functions MUST satisfy strict audit.ParseOutboxPayload.
	batch, err := relay.Claim(ctx, audit.TopicAudit, 100)
	if err != nil {
		t.Fatal(err)
	}
	defer batch.Abort(ctx)
	sawReveal := false
	for _, row := range batch.Rows() {
		req, err := audit.ParseOutboxPayload(row)
		if err != nil {
			t.Fatalf("poison audit outbox row: %v", err)
		}
		if req.EventType == "privacy.phone_revealed" {
			sawReveal = true
		}
	}
	if !sawReveal {
		t.Fatal("missing privacy.phone_revealed in op.outbox")
	}

	// Acknowledge escalation rejects non-escalation sequences and clears last_call_at on real ones.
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
	// Incident detail preserves non-zero UpdatedAt matching board.
	det, err := console.ConsoleIncidentDetail(ctx, opened.IncidentID)
	if err != nil || det.Incident.UpdatedAt.IsZero() {
		t.Fatalf("expected non-zero UpdatedAt in detail, got %+v err=%v", det.Incident.UpdatedAt, err)
	}

	// Shortening an earlier availability period advances ConsoleBoardCursor.AvailabilityAt even when another responder extends later.
	_, rA := registerOne(t, c, ids, "vht")
	_, rB := registerOne(t, c, ids, "vht")
	if _, err := console.SetAvailability(ctx, rA.ID, true, "console"); err != nil {
		t.Fatal(err)
	}
	if _, err := console.SetAvailability(ctx, rB.ID, true, "console"); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "UPDATE op.availability SET period = tstzrange(lower(period), lower(period) + interval '10 hours', '[)') WHERE responder_id = $1", rB.ID.String()); err != nil {
		t.Fatal(err)
	}
	beforeCur, err := console.ConsoleBoardCursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := console.SetAvailability(ctx, rA.ID, false, "console"); err != nil {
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
