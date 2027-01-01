//go:build integration

package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5/pgxpool"

	"sautihealth.com/sauti/internal/audit"
	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/pii"
	"sautihealth.com/sauti/internal/platform/devkeys"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/auditstore"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/platform/pg/pgtest"
)

// F-47: the check passes on a healthy store, waits for the relay, and names a
// record that somebody removed or changed, before the relay had it or after.
func TestVerifyCoverage(t *testing.T) {
	t.Setenv("SAUTI_ENV", "dev")
	c := pgtest.Cluster(t)
	ctx := pgtest.Context(t)
	pool := func(s pg.Store, role string) *pgxpool.Pool {
		p, err := pg.Connect(ctx, c.DSN(s, role), "test", 4)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(p.Close)
		return p
	}
	keys, err := devkeys.Open(devKeys(t), "test")
	if err != nil {
		t.Fatal(err)
	}
	svc := incident.NewService(opstore.New(pool(pg.StoreOperational, "op_intake")), crypto.Identifiers{Env: crypto.NewEnvelope(keys, rand.Reader)}, rand.Reader)
	relay := audit.NewRelay(opstore.New(pool(pg.StoreOperational, "op_relay")), auditstore.New(pool(pg.StoreAudit, "audit_appender")), slog.New(slog.NewTextHandler(io.Discard, nil)), nil, 50)
	report := func() uuid.UUID {
		t.Helper()
		phone, _ := pii.ParsePhone("0772123456")
		o, err := svc.StartSession(ctx, incident.StartSession{Channel: incident.ChannelUSSDAT, ProviderSessionID: "ATUid_" + uuid.NewV4().String(), Phone: phone, IdemKey: "start"})
		if err != nil {
			t.Fatal(err)
		}
		return o.IncidentID
	}
	deliver := func() {
		t.Helper()
		for n := 1; n > 0; {
			if n, err = relay.RunOnce(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}
	verify := func(olderThan string, gaps int, want ...string) {
		t.Helper()
		var out, errOut bytes.Buffer
		got := Main([]string{"verify-coverage", "--dsn", c.DSN(pg.StoreOperational, "op_readonly"), "--audit-dsn", c.DSN(pg.StoreAudit, "audit_reader"), "--older-than", olderThan}, &out, &errOut)
		if got != min(gaps, 1) || !strings.Contains(out.String(), fmt.Sprintf("gaps=%d\n", gaps)) || strings.Contains(out.String(), "coverage OK") != (gaps == 0) {
			t.Errorf("exit %d, want %d gaps:\n%s%s", got, gaps, &out, &errOut)
		}
		for _, w := range want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("no %q in:\n%s", w, &out)
			}
		}
	}

	verify("0s", 0) // an empty store
	first, second, third := report(), report(), report()
	verify("1h", 0) // the relay may still be on its way
	verify("0s", 3, audit.GapNotInLog, first.String(), second.String(), third.String())
	deliver()
	verify("0s", 0, "entries queued=3 in the ledger=3 gaps=0")

	owner := c.Owner(t, pg.StoreOperational)
	// A large store takes longer than the 5 s of a statement on the dispatch path,
	// and than the 10 s that its caller waits.
	slow, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := slow.Exec(ctx, "LOCK TABLE op.incident_events IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	free := time.AfterFunc(10500*time.Millisecond, func() { _ = slow.Commit(ctx) })
	defer free.Stop()
	verify("0s", 0)

	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pgtest.Rewrite(ctx, owner, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// An entry without a record is named, whatever the form of its time, also when a
	// relay that read more forms than PostgreSQL does has delivered it (gaps 1 and 2).
	ledger := auditstore.New(pool(pg.StoreAudit, "audit_appender"))
	for gap, east := range []int{0, 16} {
		id, at := uuid.NewV7(), time.Now().UTC().Truncate(time.Microsecond)
		sum := sha256.Sum256(id[:])
		if _, err := ledger.Append(ctx, audit.AppendRequest{EntryID: id, OccurredAt: at, EventType: "screen.answered", PayloadSHA256: sum}); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO op.outbox (id, topic, payload, delivered_at) VALUES ($1::uuid, 'audit', jsonb_build_object('entry_id', $1::uuid, 'event_id', uuidv7(), 'occurred_at', $2::text,
			'event_type', 'screen.answered', 'incident_id', NULL, 'staff_id', NULL, 'logic_version', NULL, 'payload_sha256', $3::text), now())`,
			[16]byte(id), at.In(time.FixedZone("", east*60*60)).Format("2006-01-02T15:04:05.999999-07:00"), hex.EncodeToString(sum[:]))
		verify("0s", gap+1, []string{audit.GapNoRecord, audit.GapUnread}[gap]+": ")
	}

	// An entry of a time before Sauti, which agrees with itself and with the ledger,
	// was compared with no record. The three reports are there with their entries.
	exec(`INSERT INTO op.outbox (id, topic, payload) SELECT i, 'audit', jsonb_build_object('entry_id', i, 'event_id', uuidv7(), 'occurred_at', '2025-06-01T00:00:00+00:00',
		'event_type', 'screen.answered', 'incident_id', NULL, 'staff_id', NULL, 'logic_version', NULL, 'payload_sha256', repeat('a', 64)) FROM op.id_from('2025-06-01T00:00:00Z') i`)
	deliver()
	verify("0s", 3, "entries queued=6 in the ledger=6", audit.GapMisdated+": ")

	exec("DELETE FROM op.incident_events WHERE incident_id = $1", [16]byte(first))
	verify("0s", 4, audit.GapNoRecord+": ", "incident="+first.String())
	exec("UPDATE op.incident_events SET type = 'incident.flagged', payload = '{\"flag\":\"x\"}' WHERE incident_id = $1", [16]byte(second))
	verify("0s", 5, "incident="+first.String(), audit.GapChanged+": ")

	// Whoever makes the entry fit, and hides it behind a date, meets the ledger.
	exec(`UPDATE op.outbox o SET created_at = 'infinity', payload = o.payload || jsonb_build_object('event_type', e.type, 'payload_sha256',
			encode(sha256(e.payload_salt || convert_to(e.payload::text, 'UTF8')), 'hex'))
		  FROM op.incident_events e WHERE (o.payload ->> 'event_id')::uuid = e.id AND e.type = 'incident.flagged'`)
	verify("0s", 5, "incident="+first.String(), audit.GapLedger+": ", "incident="+second.String())

	// Whoever removes the entry as well meets the ledger.
	exec("DELETE FROM op.outbox WHERE payload ->> 'event_type' IN ('session.started', 'incident.flagged')")
	exec("DELETE FROM op.incident_events")
	verify("0s", 6, audit.GapNotQueued, first.String(), second.String(), third.String())

	// What a hand writes into a row is not shown, in a line or in an error. Every
	// gap is counted, and shown if somebody asks.
	exec(`INSERT INTO op.outbox (id, topic, payload) SELECT uuidv7(), 'audit', '{"entry_id":"Jane Doe","event_id":"Jane Doe","incident_id":"Jane Doe",
		"staff_id":"Jane Doe","occurred_at":"Jane Doe","event_type":"Jane Doe"}' FROM generate_series(1, 150)`)
	exec(`INSERT INTO op.incident_events (incident_id, seq, type, actor_kind, payload, idem_key)
		SELECT id, 1000, 'jane.doe', 'system', '{}', 'by-hand' FROM op.incidents LIMIT 1`)
	verify("0s", 157, "57 gaps are not shown: --all shows each one", "type=(not one of Sauti's)")
	for args, lines := range map[string]int{"": 100, "--all": 157} {
		var out bytes.Buffer
		Main(strings.Fields("verify-coverage --older-than 0s --dsn "+c.DSN(pg.StoreOperational, "op_readonly")+" --audit-dsn "+c.DSN(pg.StoreAudit, "audit_reader")+" "+args), &out, &out)
		if got := len(regexp.MustCompile(`(?m): [0-9a-f-]{36}( |$)`).FindAllString(out.String(), -1)); got != lines || strings.Contains(strings.ToLower(out.String()), "jane") {
			t.Errorf("%q shows %d, want %d:\n%s", args, got, lines, &out)
		}
	}
}

func TestVerifyCoverageNeedsBothStores(t *testing.T) {
	t.Setenv("SAUTI_DSN", "")
	t.Setenv("SAUTI_AUDIT_DSN", "")
	for name, args := range map[string][]string{
		"no store":         {},
		"no ledger":        {"--dsn", unreachableDSN},
		"no records":       {"--audit-dsn", unreachableDSN},
		"a negative delay": {"--dsn", unreachableDSN, "--audit-dsn", unreachableDSN, "--older-than", "-1s"},
	} {
		var out, errOut bytes.Buffer
		start := time.Now()
		if code := Main(append([]string{"verify-coverage"}, args...), &out, &errOut); code != 1 || !strings.Contains(errOut.String(), "--") || time.Since(start) > time.Second {
			t.Errorf("%s: exit %d after %v: %s", name, code, time.Since(start), &errOut)
		}
	}
}
