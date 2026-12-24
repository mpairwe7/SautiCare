package respond

import (
	"context"
	"maps"
	"os"
	"strings"
	"testing"
	"time"
	"uuid"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/field"
	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/intake"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/pii"
	"sautihealth.com/sauti/internal/responder"
)

type fakeStore struct {
	id        uuid.UUID
	known     bool
	alert     dispatch.ResponderAlert
	hasAlert  bool
	until     time.Time
	on        bool
	accept    dispatch.AcceptResult
	accepted  []uuid.UUID
	declined  map[uuid.UUID]string
	available []bool
	sessions  [][]byte
	// declineCalls counts DeclineAlert calls, written or not.
	declineCalls int
	recorded     []field.Status
	exceptions   []string
	tool2        []string
}

func (f *fakeStore) FieldStatuses(context.Context, uuid.UUID, uuid.UUID) ([]field.Status, error) {
	return append([]field.Status{}, f.recorded...), nil
}
func (f *fakeStore) RecordFieldStatus(_ context.Context, _, _ uuid.UUID, status field.Status, _, _ string) (string, error) {
	f.recorded = append(f.recorded, status)
	return "on_scene", nil
}
func (f *fakeStore) RecordFieldException(_ context.Context, _, _ uuid.UUID, kind, _ string) (string, error) {
	f.exceptions = append(f.exceptions, kind)
	return "assigned", nil
}
func (f *fakeStore) RecordPendingTool2(_ context.Context, _, _ uuid.UUID, code, _ string) (string, error) {
	f.tool2 = append(f.tool2, code)
	return "on_scene", nil
}
func (f *fakeStore) FlagImplausibleArrival(context.Context, uuid.UUID, uuid.UUID, int) (bool, error) {
	return false, nil
}

func (f *fakeStore) ResponderByPhone(context.Context, []crypto.MAC) (uuid.UUID, bool, error) {
	return f.id, f.known, nil
}
func (f *fakeStore) MenuAlert(_ context.Context, session []byte, _ uuid.UUID) (dispatch.ResponderAlert, bool, error) {
	f.sessions = append(f.sessions, session)
	return f.alert, f.hasAlert, nil
}
func (f *fakeStore) AvailableUntil(context.Context, uuid.UUID) (time.Time, bool, error) {
	return f.until, f.on, nil
}
func (f *fakeStore) SetAvailability(_ context.Context, _ uuid.UUID, on bool, _ string) (responder.Period, error) {
	f.available = append(f.available, on)
	return responder.Period{From: time.Now(), Until: time.Date(2026, 11, 13, 18, 30, 0, 0, time.UTC)}, nil
}
func (f *fakeStore) AcceptAlert(_ context.Context, a, _ uuid.UUID) (dispatch.AcceptOutcome, error) {
	f.accepted = append(f.accepted, a)
	return dispatch.AcceptOutcome{Result: f.accept}, nil
}

// DeclineAlert is op.decline_alert: an alert no longer pending answers its
// stored outcome and nothing is written.
func (f *fakeStore) DeclineAlert(_ context.Context, a, _ uuid.UUID, reason string) (string, error) {
	f.declineCalls++
	if f.alert.AlertID == a && f.alert.Outcome != dispatch.OutcomePending {
		return f.alert.Outcome, nil
	}
	if f.declined == nil {
		f.declined = map[uuid.UUID]string{}
	}
	f.declined[a] = reason
	return dispatch.OutcomeDeclined, nil
}

type fakeKeys struct{}

func (fakeKeys) PhoneLookupMACs(context.Context, pii.Phone) ([]crypto.MAC, error) {
	return []crypto.MAC{{KeyID: "k", Sum: make([]byte, 32)}}, nil
}

func repoConfig(t *testing.T) (config.Bundle, location.File) {
	t.Helper()
	b, err := config.Load(os.DirFS("../../config"))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile("../../config/gated/gazetteer.yaml")
	g, err := location.ParseFile(raw)
	if err != nil {
		t.Fatal(err)
	}
	return b, g
}

func service(t *testing.T, f *fakeStore, askReasons bool) *Service {
	t.Helper()
	b, g := repoConfig(t)
	s, err := New(Config{Store: f, Keys: fakeKeys{}, Copy: b.Responder, Tool1: b.Tool1, Gazetteer: g, AskReasons: askReasons, ScreenLimit: 160,
		MinPerZone: b.Field.MinPerZone(), Tool2: b.Tool2})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func dial(t *testing.T, s *Service, text string) intake.Screen {
	t.Helper()
	return dialIn(t, s, "S", text)
}

func dialIn(t *testing.T, s *Service, session, text string) intake.Screen {
	t.Helper()
	p, _ := pii.ParsePhone("0772000301")
	sc, err := s.HandleUSSD(context.Background(), intake.USSDRequest{Provider: "at", SessionID: session, ServiceCode: "*384*2#", Phone: p, Text: text})
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	if len(sc.Text) > 160 || !config.IsGSM7(sc.Text) {
		t.Fatalf("%q: screen %q exceeds one GSM-7 USSD screen", text, sc.Text)
	}
	return sc
}

func pending(role responder.Role) dispatch.ResponderAlert {
	return dispatch.ResponderAlert{AlertID: uuid.NewV7(), IncidentID: uuid.NewV7(), Role: role, Outcome: dispatch.OutcomePending,
		Facts: dispatch.MessageFacts{Reference: "1234567894", Severity: incident.SevRed, Category: "trauma", Ward: "w01", Landmark: "w01_market"}}
}

// A number that is not a registered responder hears so and nothing else.
func TestUnregisteredNumber(t *testing.T) {
	if sc := dial(t, service(t, &fakeStore{}, false), ""); !sc.End || !strings.Contains(sc.Text, "not registered") {
		t.Fatalf("%+v", sc)
	}
}

// The menu shows the pending alert (incident number, colour, category) and
// the choices; "1" accepts and gives where to go; a late accept hears
// "already taken".
func TestAcceptFromTheMenu(t *testing.T) {
	f := &fakeStore{id: uuid.NewV7(), known: true, alert: pending(responder.RoleVHT), hasAlert: true, accept: dispatch.Accepted}
	s := service(t, f, false)
	menu := dial(t, s, "")
	if menu.End || !strings.Contains(menu.Text, "123 456 7894") || !strings.Contains(menu.Text, "RED") ||
		!strings.Contains(menu.Text, "1 Accept") || !strings.Contains(menu.Text, "2 Decline") || !strings.Contains(menu.Text, "3 Availability") {
		t.Fatalf("menu %q", menu.Text)
	}
	_, g := repoConfig(t)
	w, _ := g.Ward("w01")
	done := dial(t, s, "1")
	if !done.End || !strings.Contains(done.Text, "123 456 7894") || !strings.Contains(done.Text, w.Name.EN) || len(f.accepted) != 1 ||
		!strings.Contains(done.Text, "bridge line") {
		t.Fatalf("accepted %q %v", done.Text, f.accepted)
	}
	f.accept = dispatch.AlreadyTaken
	if sc := dial(t, s, "1"); !sc.End || !strings.Contains(sc.Text, "Already taken") {
		t.Fatalf("late accept %q", sc.Text)
	}
}

// Decision 6: before the amendment a decline asks no reason; after it, the
// closed list of the alert's role (last option Other) — scenario 10: reason
// 3 for a transporter is "Bike or fuel problem". An invalid choice
// re-prompts; the accumulated USSD text still resolves.
func TestDeclineWithAndWithoutReasons(t *testing.T) {
	f := &fakeStore{id: uuid.NewV7(), known: true, alert: pending(responder.RoleTransporter), hasAlert: true}
	if sc := dial(t, service(t, f, false), "2"); !sc.End || f.declined[f.alert.AlertID] != "" {
		t.Fatalf("protocol mode decline %q %v", sc.Text, f.declined)
	}
	f = &fakeStore{id: uuid.NewV7(), known: true, alert: pending(responder.RoleTransporter), hasAlert: true}
	s := service(t, f, true)
	why := dial(t, s, "2")
	if why.End || !strings.Contains(why.Text, "3 Bike or fuel problem") || !strings.Contains(why.Text, "6 Other") {
		t.Fatalf("reasons %q", why.Text)
	}
	if sc := dial(t, s, "2*9"); sc.End || !strings.Contains(sc.Text, "Choose a number") {
		t.Fatalf("invalid reason %q", sc.Text)
	}
	if sc := dial(t, s, "2*9*3"); !sc.End || f.declined[f.alert.AlertID] != "bike_or_fuel" {
		t.Fatalf("declined %q %v", sc.Text, f.declined)
	}
}

// Availability on and off (decision 5: 8 hours), with the end time in
// Uganda time; an invalid choice at the top re-prompts.
func TestAvailabilityFromTheMenu(t *testing.T) {
	f := &fakeStore{id: uuid.NewV7(), known: true}
	s := service(t, f, false)
	top := dial(t, s, "")
	if top.End || strings.Contains(top.Text, "1 Accept") || !strings.Contains(top.Text, "3 Availability") {
		t.Fatalf("no-alert menu %q", top.Text)
	}
	if sc := dial(t, s, "3"); sc.End || !strings.Contains(sc.Text, "off duty") {
		t.Fatalf("availability menu %q", sc.Text)
	}
	if sc := dial(t, s, "3*1"); !sc.End || !strings.Contains(sc.Text, "21:30") {
		t.Fatalf("on %q", sc.Text)
	}
	if sc := dial(t, s, "7*3*2"); !sc.End || !strings.Contains(sc.Text, "off duty") || len(f.available) != 2 || f.available[1] {
		t.Fatalf("invalid then off %q %v", sc.Text, f.available)
	}
	// "1" with no alert at all is invalid, not an accept.
	if sc := dial(t, s, "1"); sc.End || len(f.accepted) != 0 {
		t.Fatalf("accept with no alert %q", sc.Text)
	}
}

// C1: a responder who accepted (by voice, or on an earlier session) dials
// again and sees where to go — the incident number, ward and landmark — not
// "no active alert".
func TestMenuShowsTheActiveAssignment(t *testing.T) {
	a := pending(responder.RoleVHT)
	a.Outcome, a.Assigned = dispatch.OutcomeAccepted, true
	f := &fakeStore{id: uuid.NewV7(), known: true, alert: a, hasAlert: true}
	s := service(t, f, false)
	_, g := repoConfig(t)
	w, _ := g.Ward("w01")
	top := dial(t, s, "")
	if top.End || !strings.Contains(top.Text, "123 456 7894") || !strings.Contains(top.Text, w.Name.EN) ||
		strings.Contains(top.Text, "1 Accept") || !strings.Contains(top.Text, "3 Availability") || !strings.Contains(top.Text, "Bridge.") {
		t.Fatalf("assigned menu %q", top.Text)
	}
	if strings.Contains(top.Text, "0772") || strings.Contains(top.Text, "+256") {
		t.Fatalf("assigned menu revealed a caller number: %q", top.Text)
	}
	if sc := dial(t, s, "1*1"); !sc.End || len(f.accepted) != 0 || len(f.recorded) != 1 || f.recorded[0] != field.Arrived {
		t.Fatalf("field arrival on an assignment %q recorded %v accepted %v", sc.Text, f.recorded, f.accepted)
	}
	// Accepted but no longer assigned (stood down after the incident closed): nothing to show.
	a.Assigned = false
	f.alert = a
	if top := dial(t, s, ""); strings.Contains(top.Text, w.Name.EN) {
		t.Fatalf("closed assignment shown %q", top.Text)
	}
}

// I3: every callback of one USSD session reads the alert pinned to that
// session (the same key each time); another session or provider has its own.
func TestMenuSessionsAreKeyed(t *testing.T) {
	f := &fakeStore{id: uuid.NewV7(), known: true, alert: pending(responder.RoleVHT), hasAlert: true}
	s := service(t, f, true)
	dialIn(t, s, "S1", "")
	dialIn(t, s, "S1", "2")
	dialIn(t, s, "S2", "")
	if len(f.sessions) != 3 || len(f.sessions[0]) != 32 || string(f.sessions[0]) != string(f.sessions[1]) ||
		string(f.sessions[0]) == string(f.sessions[2]) {
		t.Fatalf("session keys %x", f.sessions)
	}
}

// The decline result names the incident it declined.
func TestDeclinedNamesTheIncident(t *testing.T) {
	f := &fakeStore{id: uuid.NewV7(), known: true, alert: pending(responder.RoleVHT), hasAlert: true}
	if sc := dial(t, service(t, f, false), "2"); !sc.End || !strings.Contains(sc.Text, "123 456 7894") {
		t.Fatalf("declined %q", sc.Text)
	}
}

// CodeRabbit PR #11 (4560453658): a callback retried after its decline was
// committed (or after the alert closed) gets the same answer: "2" on the
// session's pinned alert, no longer pending, asks op.decline_alert, which
// answers the stored outcome without writing — not "2" ignored and the "3"
// of the reason read as Availability. An open assignment is not declined by
// a stray "2": the menu shows it again.
func TestARetriedDeclineGetsTheSameAnswer(t *testing.T) {
	for _, askReasons := range []bool{false, true} {
		f := &fakeStore{id: uuid.NewV7(), known: true, alert: pending(responder.RoleTransporter), hasAlert: true}
		s := service(t, f, askReasons)
		text := "2"
		if askReasons {
			text = "2*3"
		}
		first := dial(t, s, text)
		f.alert.Outcome = dispatch.OutcomeDeclined // committed by the first callback
		again := dial(t, s, text)
		if !first.End || !again.End || again.Text != first.Text || len(f.declined) != 1 {
			t.Fatalf("reasons=%v: first %q, retried %q, declines written %v", askReasons, first.Text, again.Text, f.declined)
		}
	}
	f := &fakeStore{id: uuid.NewV7(), known: true, alert: pending(responder.RoleVHT), hasAlert: true}
	f.alert.Outcome = dispatch.OutcomeNoResponse // lapsed before the answer reached Sauti
	if sc := dial(t, service(t, f, true), "2*3"); !sc.End || !strings.Contains(sc.Text, "No longer needed") || len(f.declined) != 0 {
		t.Fatalf("decline of a lapsed alert %q %v", sc.Text, f.declined)
	}
	a := pending(responder.RoleVHT)
	a.Outcome, a.Assigned = dispatch.OutcomeAccepted, true
	f = &fakeStore{id: uuid.NewV7(), known: true, alert: a, hasAlert: true}
	if sc := dial(t, service(t, f, false), "1*2"); !sc.End || f.declineCalls != 0 || len(f.exceptions) != 1 || f.exceptions[0] != "cannot_find" {
		t.Fatalf("field cannot-find on the assignment %q (declines asked %d, exceptions %v)", sc.Text, f.declineCalls, f.exceptions)
	}
	f = &fakeStore{id: uuid.NewV7(), known: true}
	if sc := dial(t, service(t, f, false), "2"); sc.End || f.declineCalls != 0 {
		t.Fatalf("2 with no alert %q (declines asked %d)", sc.Text, f.declineCalls)
	}
}

// F-26: an alert that lapsed while its role is still open (Actionable) is
// offered like a pending one, and "1" accepts it: the store counts a late
// acceptance. Its decline writes nothing and is thanked; a lapsed alert whose
// role was taken is not offered at all.
func TestALapsedAlertWithItsRoleOpenCanBeAccepted(t *testing.T) {
	for _, role := range []responder.Role{responder.RoleVHT, responder.RoleTransporter} {
		a := pending(role)
		a.Outcome, a.Actionable = dispatch.OutcomeNoResponse, true
		f := &fakeStore{id: uuid.NewV7(), known: true, alert: a, hasAlert: true, accept: dispatch.Accepted}
		s := service(t, f, false)
		if menu := dial(t, s, ""); menu.End || !strings.Contains(menu.Text, "1 Accept") || !strings.Contains(menu.Text, "123 456 7894") {
			t.Fatalf("%s: lapsed, role open: menu %q", role, menu.Text)
		}
		if done := dial(t, s, "1"); !done.End || len(f.accepted) != 1 || f.accepted[0] != a.AlertID || !strings.Contains(done.Text, "bridge line") {
			t.Fatalf("%s: late accept %q %v", role, done.Text, f.accepted)
		}
		if sc := dial(t, s, "2"); !sc.End || strings.Contains(sc.Text, "No longer needed") || len(f.declined) != 0 {
			t.Fatalf("%s: decline of a lapsed alert still open %q %v", role, sc.Text, f.declined)
		}
	}
	a := pending(responder.RoleVHT)
	a.Outcome = dispatch.OutcomeNoResponse // lapsed, and the role was taken since
	f := &fakeStore{id: uuid.NewV7(), known: true, alert: a, hasAlert: true, accept: dispatch.Accepted}
	s := service(t, f, false)
	if menu := dial(t, s, ""); strings.Contains(menu.Text, "1 Accept") {
		t.Fatalf("lapsed, role taken: menu %q", menu.Text)
	}
	if sc := dial(t, s, "1"); sc.End || len(f.accepted) != 0 {
		t.Fatalf("lapsed, role taken: 1 %q %v", sc.Text, f.accepted)
	}
}

// CodeRabbit PR #11 (4560453670): every availability screen is checked at
// start, off duty as well as on, with and without the invalid-choice line:
// an off-duty text that fits alone but not with the two options is refused.
func TestAvailabilityScreensAreCheckedInBothStates(t *testing.T) {
	b, g := repoConfig(t)
	cp := b.Responder
	cp.Menu = maps.Clone(cp.Menu)
	options := len("\n1 ") + len(cp.Text("switch_on", "en")) + len("\n2 ") + len(cp.Text("switch_off", "en"))
	cp.Menu["switched_off"] = config.Text{"en": strings.Repeat("o", 160-options+1)} // fits alone, not with the options
	_, err := New(Config{Store: &fakeStore{}, Keys: fakeKeys{}, Copy: cp, Tool1: b.Tool1, Gazetteer: g, ScreenLimit: 160})
	if err == nil || !strings.Contains(err.Error(), "availability/off/false/en") {
		t.Fatalf("an oversized off-duty screen was accepted: %v", err)
	}
	cp.Menu["switched_off"] = b.Responder.Menu["switched_off"]
	cp.Menu["invalid"] = config.Text{"en": strings.Repeat("i", 160-options+1)}
	_, err = New(Config{Store: &fakeStore{}, Keys: fakeKeys{}, Copy: cp, Tool1: b.Tool1, Gazetteer: g, ScreenLimit: 160})
	if err == nil || !strings.Contains(err.Error(), "availability/off/true/en") || !strings.Contains(err.Error(), "availability/on/true/en") {
		t.Fatalf("an oversized invalid-choice screen was accepted: %v", err)
	}
}

func TestAssignedMenuRecordsPendingTool2Only(t *testing.T) {
	a := pending(responder.RoleTransporter)
	a.Outcome, a.Assigned = dispatch.OutcomeAccepted, true
	f := &fakeStore{id: uuid.NewV7(), known: true, alert: a, hasAlert: true}
	s := service(t, f, false)
	if sc := dial(t, s, "1*4"); !sc.End || !strings.Contains(sc.Text, "PENDING-FIELD") {
		t.Fatalf("tool2 before arrival %q", sc.Text)
	}
	f.recorded = []field.Status{field.Arrived}
	menu := dial(t, s, "1*4")
	if menu.End || !strings.Contains(menu.Text, "PENDING-TOOL2") {
		t.Fatalf("tool2 menu %q", menu.Text)
	}
	if sc := dial(t, s, "1*4*1"); !sc.End || len(f.tool2) != 1 || f.tool2[0] != "pending_tool2_outcome_1" {
		t.Fatalf("pending tool2 %q %v", sc.Text, f.tool2)
	}
}

func TestAssignedMenuNeverShowsACallerNumber(t *testing.T) {
	a := pending(responder.RoleVHT)
	a.Outcome, a.Assigned = dispatch.OutcomeAccepted, true
	f := &fakeStore{id: uuid.NewV7(), known: true, alert: a, hasAlert: true}
	top := dial(t, service(t, f, false), "")
	for _, leak := range []string{"0772", "+256", "caller number"} {
		if strings.Contains(strings.ToLower(top.Text), leak) {
			t.Fatalf("menu leaked %q: %q", leak, top.Text)
		}
	}
}
