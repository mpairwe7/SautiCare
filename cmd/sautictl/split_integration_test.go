//go:build integration

package main

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
	"uuid"

	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/platform/pg/pgtest"
)

// F-48: a split sends helpers, so it is confirmed first. It undoes the merge
// that was shown: while one coordinator types the word, another splits the pair
// and it is merged again, and that later merge stays.
func TestASplitUndoesTheMergeThatWasConfirmed(t *testing.T) {
	t.Setenv("SAUTI_ENV", "dev")
	c := pgtest.Cluster(t)
	pool, err := pg.Connect(t.Context(), c.DSN(pg.StoreOperational, "op_intake"), "test", 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	in := opstore.New(pool)
	add := func(id uuid.UUID, typ incident.EventType, payload, logic, key string) {
		t.Helper()
		if _, err := in.Append(t.Context(), incident.AppendParams{IncidentID: id, Type: typ, Payload: []byte(payload),
			ActorKind: incident.ActorSystem, IdemKey: key, LogicVersion: logic}); err != nil {
			t.Fatal(err)
		}
	}
	dispatching := func() incident.Opened {
		t.Helper()
		ref, err := incident.NewReference(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		o, err := in.OpenIncident(t.Context(), incident.OpenParams{Reference: ref, Channel: incident.ChannelUSSDAT, SessionID: uuid.NewV7(),
			ProviderSessionID: "ATUid_" + uuid.NewV4().String(), NetworkCode: "64110", IdemKey: "ussd:at:start",
			Phone: crypto.Sealed{KeyID: "dev:k:2", Ciphertext: []byte{1, 2, 3}}, PhoneMAC: crypto.MAC{KeyID: "dev:k:2", Sum: make([]byte, 32)}})
		if err != nil {
			t.Fatal(err)
		}
		add(o.IncidentID, incident.EvScreenAnswered, `{"screen":3,"field":"category","value":"trauma"}`, "", "category")
		add(o.IncidentID, incident.EvClassified, `{"severity":"red"}`, "tool1-test+sha256:000000000000", "classified")
		add(o.IncidentID, incident.EvDispatchReady, `{"zone":{"col":902,"row":84},"location_quality":"landmark"}`, "", "ready")
		return o
	}
	survivor, member := dispatching(), dispatching()
	merge := func(round string) {
		t.Helper()
		add(member.IncidentID, incident.EvMerged, fmt.Sprintf(`{"into":%q}`, survivor.IncidentID), "", "merged:"+round)
		add(survivor.IncidentID, incident.EvMergeAbsorbed, fmt.Sprintf(`{"from":%q,"t1":%q}`, member.IncidentID, member.T1.UTC().Format(time.RFC3339Nano)), "", "absorbed:"+round)
	}
	state := func() incident.State {
		t.Helper()
		p, err := in.Projection(t.Context(), member.IncidentID)
		if err != nil {
			t.Fatal(err)
		}
		return p.State
	}
	args := []string{"incident", "split", "--dsn", c.DSN(pg.StoreOperational, "op_console"),
		"--survivor", survivor.IncidentID.String(), "--member", member.IncidentID.String(), "--staff", uuid.NewV7().String()}
	refused := func(why string) {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := Main(args, &out, &errOut); code != 1 || !strings.Contains(errOut.String(), why) {
			t.Fatalf("exit %d, %s%s, want %q", code, out.String(), errOut.String(), why)
		}
	}
	atTerminal(t, strings.NewReader("split\n"))
	refused("was never merged")
	merge("first")
	atTerminal(t, strings.NewReader("no\n"))
	refused("not confirmed")
	if state() != incident.StateMerged || !strings.Contains(question.String(), member.IncidentID.String()+" was merged at ") {
		t.Fatalf("%s after a refusal, asked %q", state(), question.String())
	}
	split := func() {
		t.Helper()
		var out, errOut bytes.Buffer
		if code := Main(append(args, "--yes"), &out, &errOut); code != 0 || state() != incident.StateDispatching {
			t.Fatalf("exit %d, %s, state %s", code, errOut.String(), state())
		}
	}
	operator = func() (io.Reader, io.Writer) {
		split()
		merge("second")
		return strings.NewReader("split\n"), io.Discard
	}
	refused("merge sequence changed")
	if state() != incident.StateMerged {
		t.Fatalf("the later merge was undone: %s", state())
	}
	split()
}
