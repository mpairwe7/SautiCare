package ems

import (
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"go.yaml.in/yaml/v4"

	"sautihealth.com/sauti/internal/location"
)

// The scenarios S1-S8 of the design, played on the demo's own configuration
// (config/ems.yaml) and gazetteer: they check the rules and that the
// layout gives every scenario the geometry it needs.

type harness struct {
	t    *testing.T
	w    *World
	wall time.Time
}

func loadWorld(t *testing.T) *harness {
	t.Helper()
	gazRaw, err := os.ReadFile("../../../config/gated/gazetteer.yaml")
	if err != nil {
		t.Fatal(err)
	}
	gaz, err := location.ParseFile(gazRaw)
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Wards []struct {
			ID     string `yaml:"id"`
			Centre Point  `yaml:"centre"`
		} `yaml:"wards"`
	}
	if err := yaml.Unmarshal(gazRaw, &file); err != nil {
		t.Fatal(err)
	}
	centres := map[string]Point{}
	for _, w := range file.Wards {
		centres[w.ID] = w.Centre
	}
	geo := GeoFrom(gaz, centres)
	raw, err := os.ReadFile("../../../config/ems.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := ParseConfig(raw, geo)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Sim.Pace = 30
	wall := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	return &harness{t: t, w: New(cfg, geo, wall), wall: wall}
}

// step moves the wall clock one second on: 30 simulated seconds.
func (h *harness) step() {
	h.wall = h.wall.Add(time.Second)
	h.w.Tick(h.wall)
}

// until steps until cond holds, failing after max steps.
func (h *harness) until(what string, max int, cond func() bool) {
	h.t.Helper()
	// The test is the world's only goroutine: cond reads it unlocked.
	for i := 0; i < max; i++ {
		if cond() {
			return
		}
		h.step()
	}
	h.t.Fatalf("never: %s\n%s", what, h.timeline())
}

func (h *harness) timeline() string {
	var b strings.Builder
	for _, inc := range h.w.incidents {
		b.WriteString(inc.Ref + " " + inc.State + "\n")
		for _, e := range inc.Timeline {
			b.WriteString("  " + e.At.Format("15:04:05") + " " + e.Msg + " " + e.Text + "\n")
		}
	}
	return b.String()
}

func (h *harness) device(id string, d Device) {
	h.t.Helper()
	if err := h.w.SetDevice(h.wall, id, d); err != nil {
		h.t.Fatal(err)
	}
}

// report calls from a caller: the app on a smartphone, USSD on a feature
// phone (type 1, then the ward and landmark of the caller's place).
func (h *harness) report(caller string) *Incident {
	h.t.Helper()
	a := h.w.actor(caller)
	if a.Device == Smart {
		if _, err := h.w.Report(h.wall, caller, "injury"); err != nil {
			h.t.Fatal(err)
		}
	} else {
		var lm Place
		for _, s := range h.w.cfg.Actors {
			if s.ID == caller {
				lm, _ = h.w.geo.landmark(s.Landmark)
			}
		}
		tok, _, _, err := h.w.USSD(h.wall, caller, "", "")
		if err != nil {
			h.t.Fatal(err)
		}
		wardKey, placeKey := "", ""
		for i, wd := range h.w.geo.Wards {
			if wd.ID == lm.Ward {
				wardKey = string(rune('1' + i))
			}
		}
		n := 0
		for _, l := range h.w.geo.Landmarks {
			if l.Ward == lm.Ward {
				n++
				if l.ID == lm.ID {
					placeKey = string(rune('0' + n))
				}
			}
		}
		for _, in := range []string{"1", wardKey, placeKey} {
			var text string
			var end bool
			tok, text, end, err = h.w.USSD(h.wall, caller, tok, in)
			if err != nil {
				h.t.Fatal(err)
			}
			if end && !strings.Contains(text, "received") {
				h.t.Fatalf("report on USSD ended: %s", text)
			}
		}
	}
	return h.w.incidents[len(h.w.incidents)-1]
}

func (h *harness) offerTo(actor string) *Offer {
	for _, o := range h.w.offers {
		if o.Actor == actor {
			return o
		}
	}
	return nil
}

// choose acts on an actor's menu option whose act starts with prefix,
// through the channel their phone has: the app, a USSD push, or an SMS.
func (h *harness) choose(actor, prefix string) {
	h.t.Helper()
	h.w.mu.Lock()
	a := h.w.actor(actor)
	m := h.w.menu(a)
	var opt *Option
	for i := range m.Options {
		if strings.HasPrefix(m.Options[i].act, prefix) {
			opt = &m.Options[i]
		}
	}
	h.w.mu.Unlock()
	if opt == nil {
		h.t.Fatalf("%s has no %q on their menu %q %v\n%s", actor, prefix, m.Text, m.Options, h.timeline())
	}
	if a.Device == Smart {
		if _, err := h.w.Act(h.wall, actor, opt.act); err != nil {
			h.t.Fatalf("%s %s: %v", actor, opt.act, err)
		}
		return
	}
	// A feature phone: dial the code; the menu opens at the stage (R10).
	tok, text, end, err := h.w.USSD(h.wall, actor, "", "")
	if err != nil || end {
		h.t.Fatalf("%s dialled %s: %q %v", actor, Code, text, err)
	}
	if _, text, _, err = h.w.USSD(h.wall, actor, tok, opt.Key); err != nil {
		h.t.Fatal(err)
	} else if strings.Contains(text, "Choose") {
		h.t.Fatalf("%s: %s", actor, text)
	}
}

func (h *harness) got(actor, msg string) bool {
	for _, m := range h.w.msgs {
		if m.To == actor && m.ID == msg {
			return true
		}
	}
	return false
}

func (h *harness) mustGet(actor string, msgs ...string) {
	h.t.Helper()
	for _, msg := range msgs {
		if !h.got(actor, msg) {
			h.t.Errorf("%s never got %s\n%s", actor, msg, h.timeline())
		}
	}
}

func (h *harness) mustNotGet(actor string, msgs ...string) {
	h.t.Helper()
	for _, msg := range msgs {
		if h.got(actor, msg) {
			h.t.Errorf("%s got %s", actor, msg)
		}
	}
}

func (h *harness) status(actor string) Status {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	return h.w.status(h.w.actor(actor))
}

func (h *harness) stage(actor string) string {
	h.w.mu.Lock()
	defer h.w.mu.Unlock()
	for _, j := range h.w.jobsOf(actor) {
		if j.Role != RoleStandby {
			return j.Stage
		}
	}
	return ""
}

// allAvailable: everyone is back to Available once the incident closed.
func (h *harness) allAvailable() {
	h.t.Helper()
	for _, a := range h.w.actors {
		if st := h.status(a.ID); st != Available {
			h.t.Errorf("%s is %s after the close", a.ID, st)
		}
	}
}

// ---------- The layout ----------

func TestLayoutGivesEachScenarioItsGeometry(t *testing.T) {
	cases := []struct{ caller, first, mode string }{
		{"caller-1", "vht-1", "walk"},   // S1
		{"caller-2", "boda-2", "boda"},  // S2
		{"caller-3", "vht-3", "pickup"}, // S3
		{"caller-4", "vht-4", "pickup"}, // S8, incident 1
		{"caller-5", "boda-5", "boda"},  // alone, incident 2 is an S2
		{"caller-6", "vht-2", "walk"},
	}
	for _, c := range cases {
		h := loadWorld(t)
		inc := h.report(c.caller)
		o := h.offerTo(c.first)
		if o == nil || o.Incident != inc.ID || o.mode != c.mode {
			t.Errorf("%s: want %s offered (%s), offers %+v", c.caller, c.first, c.mode, h.w.offers)
		}
		if len(h.w.offersFor(inc.ID, OfFirst)) != 1 {
			t.Errorf("%s: R1 asks one first responder at a time", c.caller)
		}
	}
}

// ---------- S1: the VHT walks ----------

func s1(t *testing.T, devices string) *harness {
	h := loadWorld(t)
	if devices != "" {
		if err := h.w.ResetWith(h.wall, devices); err != nil {
			t.Fatal(err)
		}
	}
	inc := h.report("caller-1")
	h.mustGet("caller-1", "M1")
	h.mustGet("amb-4", "M2")
	if h.status("amb-4") != Standby {
		t.Fatalf("amb-4 is %s, want standby from the report (R5)", h.status("amb-4"))
	}
	h.choose("vht-1", "accept")
	h.mustGet("vht-1", "M4")
	h.mustGet("caller-1", "M5")
	h.mustGet("amb-4", "M6")
	h.mustGet("boda-1", "M7")
	if h.status("boda-1") != Standby {
		t.Fatalf("boda-1 is %s, want standby (R4)", h.status("boda-1"))
	}
	h.until("VHT 1 on scene", 40, func() bool { return h.stage("vht-1") == SgOnScene })
	if inc.State != StAssessing {
		t.Errorf("state %s", inc.State)
	}
	return h
}

func TestS1A_AmbulanceNeeded(t *testing.T) {
	for _, devices := range []string{"feature", "smart", "mixed"} {
		t.Run(devices, func(t *testing.T) {
			h := s1(t, devices)
			inc := h.w.incidents[0]
			h.choose("vht-1", "assess:ambulance")
			h.mustGet("amb-4", "M11")
			h.mustGet("boda-1", "M14")
			h.choose("amb-4", "ack")
			if len(h.w.offers) != 0 {
				t.Fatalf("nobody is asked anything once the ambulance acknowledged: %+v", h.w.offers)
			}
			h.mustGet("vht-1", "M13")
			h.mustGet("caller-1", "M13")
			h.until("ambulance on scene", 80, func() bool { return h.stage("amb-4") == SgPickupReady })
			if h.status("vht-1") != Engaged {
				t.Error("the VHT stays with the victim until the handover")
			}
			h.choose("amb-4", "picked")
			if h.status("vht-1") == Engaged {
				t.Error("the VHT is released at the handover")
			}
			h.until("at the facility", 80, func() bool { return h.stage("amb-4") == SgAtFacility })
			h.mustGet("amb-4", "M15")
			h.choose("amb-4", "delivered")
			if inc.State != StClosed {
				t.Fatalf("state %s", inc.State)
			}
			for _, k := range []string{"reported", "accepted", "on_scene", "assessed", "ambulance_acknowledged", "ambulance_on_scene", "delivered", "closed"} {
				if inc.Times[k].IsZero() {
					t.Errorf("no %s timestamp", k)
				}
			}
			h.allAvailable()
		})
	}
}

func TestS1B_BodaTransport(t *testing.T) {
	h := s1(t, "")
	inc := h.w.incidents[0]
	h.choose("vht-1", "assess:boda")
	h.mustGet("boda-1", "M12")
	h.mustGet("amb-4", "M14")
	h.choose("boda-1", "ack")
	h.mustGet("vht-1", "M13")
	h.mustGet("caller-1", "M13")
	h.until("boda transporting", 60, func() bool { return h.stage("boda-1") == SgTransporting })
	if h.status("vht-1") != Available {
		t.Error("the VHT is Available once the rider has the victim")
	}
	h.until("at the facility", 60, func() bool { return h.stage("boda-1") == SgAtFacility })
	h.choose("boda-1", "delivered")
	if inc.State != StClosed {
		t.Fatal(inc.State)
	}
	h.allAvailable()
}

func TestS1C_NoTransport(t *testing.T) {
	h := s1(t, "")
	h.choose("vht-1", "assess:none")
	h.mustGet("boda-1", "M14")
	h.mustGet("amb-4", "M14")
	if h.w.incidents[0].State != StClosed {
		t.Fatal(h.w.incidents[0].State)
	}
	h.allAvailable()
}

// ---------- S2: the boda rider is first ----------

func s2(t *testing.T) *harness {
	h := loadWorld(t)
	h.report("caller-2")
	h.mustGet("amb-1", "M2")
	h.choose("boda-2", "accept")
	h.mustGet("boda-2", "M4")
	h.mustGet("caller-2", "M5")
	h.mustGet("amb-1", "M6")
	for _, a := range h.w.actors {
		if a.Kind == KindVHT && (h.got(a.ID, "M3") || h.got(a.ID, "M7")) {
			t.Errorf("S2 involves no VHT: %s was contacted", a.ID)
		}
	}
	h.until("boda on scene", 40, func() bool { return h.stage("boda-2") == SgOnScene })
	return h
}

func TestS2A_BodaDispatchesTheAmbulance(t *testing.T) {
	h := s2(t)
	h.choose("boda-2", "assess:ambulance")
	h.choose("amb-1", "ack")
	h.mustGet("boda-2", "M13")
	h.mustGet("caller-2", "M13")
	h.until("ambulance on scene", 80, func() bool { return h.stage("amb-1") == SgPickupReady })
	h.choose("amb-1", "picked")
	h.until("at the facility", 80, func() bool { return h.stage("amb-1") == SgAtFacility })
	h.choose("amb-1", "delivered")
	h.allAvailable()
}

func TestS2B_BodaTransportsHimself(t *testing.T) {
	h := s2(t)
	h.choose("boda-2", "assess:self")
	h.mustGet("amb-1", "M14")
	h.mustGet("caller-2", "M13")
	h.until("at the facility", 80, func() bool { return h.stage("boda-2") == SgAtFacility })
	h.choose("boda-2", "delivered")
	h.allAvailable()
}

func TestS2C_NoTransport(t *testing.T) {
	h := s2(t)
	h.choose("boda-2", "assess:none")
	h.mustGet("amb-1", "M14")
	h.allAvailable()
}

// ---------- S3: the VHT is picked up ----------

func s3(t *testing.T) *harness {
	h := loadWorld(t)
	h.report("caller-3")
	h.mustGet("amb-5", "M2")
	h.choose("vht-3", "accept")
	h.mustGet("caller-3", "M5")
	h.mustGet("amb-5", "M6")
	h.mustNotGet("vht-3", "M4")
	if o := h.offerTo("boda-4"); o == nil || o.Msg != "M8" {
		t.Fatalf("boda-4, the rider nearest VHT 3, gets M8: %+v", h.w.offers)
	}
	h.choose("boda-4", "accept")
	h.mustGet("vht-3", "M9")
	h.until("VHT 3 on scene", 60, func() bool { return h.stage("vht-3") == SgOnScene })
	if h.stage("boda-4") != SgWaiting {
		t.Fatalf("boda-4 waits on scene, is %s", h.stage("boda-4"))
	}
	return h
}

func TestS3A_AmbulanceNeeded(t *testing.T) {
	h := s3(t)
	h.choose("vht-3", "assess:ambulance")
	h.mustGet("boda-4", "M14")
	h.choose("amb-5", "ack")
	h.mustGet("vht-3", "M13")
	h.until("ambulance on scene", 80, func() bool { return h.stage("amb-5") == SgPickupReady })
	h.choose("amb-5", "picked")
	h.until("at the facility", 80, func() bool { return h.stage("amb-5") == SgAtFacility })
	h.choose("amb-5", "delivered")
	h.allAvailable()
}

func TestS3B_TheRiderOnSceneTransports(t *testing.T) {
	h := s3(t)
	h.choose("vht-3", "assess:boda")
	if o := h.offerTo("boda-4"); o == nil || o.Msg != "M12" {
		t.Fatalf("the rider who brought the VHT gets M12: %+v", h.w.offers)
	}
	h.mustGet("amb-5", "M14")
	h.choose("boda-4", "ack")
	h.until("at the facility", 80, func() bool { return h.stage("boda-4") == SgAtFacility })
	h.choose("boda-4", "delivered")
	h.allAvailable()
}

func TestS3C_NoTransport(t *testing.T) {
	h := s3(t)
	h.choose("vht-3", "assess:none")
	h.mustGet("boda-4", "M14")
	h.mustGet("amb-5", "M14")
	h.allAvailable()
}

// ---------- S4: the cascade ----------

func TestS4_DeclineMovesToTheNextNearestAndChangesTheScenario(t *testing.T) {
	h := loadWorld(t)
	inc := h.report("caller-1")
	h.choose("vht-1", "decline")
	// Without VHT 1, Boda 1 is nearer than any VHT: the call continues as S2.
	o := h.offerTo("boda-1")
	if o == nil || o.mode != "boda" {
		t.Fatalf("boda-1 next, as S2: %+v", h.w.offers)
	}
	// Boda 1 lets it time out; Boda 3 is next, then VHT 5 (farther than
	// 300 m: S3).
	h.until("boda-1 times out", 400, func() bool { return h.offerTo("boda-3") != nil })
	h.choose("boda-3", "decline")
	if o := h.offerTo("vht-5"); o == nil || o.mode != "pickup" {
		t.Fatalf("vht-5 next, as S3: %+v", h.w.offers)
	}
	if h.status("amb-4") != Standby {
		t.Error("the ambulance stays on standby throughout")
	}
	if h.offerTo("vht-1") != nil || h.offerTo("boda-1") != nil {
		t.Error("a decliner is not offered the incident again")
	}
	answers := map[string]string{}
	for _, c := range inc.Contacts {
		answers[c.Actor+" "+c.Msg] = c.Answer
	}
	if answers["vht-1 M3"] != "declined" || answers["boda-1 M3"] != "no_answer" || answers["boda-3 M3"] != "declined" {
		t.Errorf("contacts %v", answers)
	}
	h.choose("vht-5", "accept")
	h.mustGet("caller-1", "M5")
}

// ---------- S5: the ambulance cannot go ----------

func TestS5_NoAcknowledgementGoesToTheNextAmbulance(t *testing.T) {
	h := s1(t, "")
	h.choose("vht-1", "assess:ambulance")
	h.mustGet("amb-4", "M11")
	h.until("amb-4 times out; amb-2 dispatched", 400, func() bool { return h.offerTo("amb-2") != nil })
	if h.offerTo("amb-2").Msg != "M11" {
		t.Fatal(h.offerTo("amb-2").Msg)
	}
	h.choose("amb-2", "ack")
	h.mustGet("vht-1", "M13")
	h.mustGet("caller-1", "M13")
}

func TestS5_NoAmbulanceEscalatesAtOnce(t *testing.T) {
	h := s1(t, "")
	for _, id := range []string{"amb-1", "amb-2", "amb-3", "amb-5"} {
		if _, err := h.w.Act(h.wall, id, "off"); err != nil {
			t.Fatal(err)
		}
	}
	h.choose("vht-1", "assess:ambulance")
	h.choose("amb-4", "decline")
	inc := h.w.incidents[0]
	if inc.State != StEscalated {
		t.Fatalf("state %s, want escalated at once (R12)", inc.State)
	}
	h.mustGet("agent", "M16")
	h.mustGet("caller-1", "M17")
	h.mustGet("vht-1", "M17")
	if _, err := h.w.Agent(h.wall, inc.ID, "call", "ems", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := h.w.Agent(h.wall, inc.ID, "outcome", "", "Taken by private car to Test Health Centre 1"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.w.Agent(h.wall, inc.ID, "close", "", ""); err != nil {
		t.Fatal(err)
	}
	h.mustGet("vht-1", "M14")
	if inc.State != StClosed {
		t.Fatal(inc.State)
	}
}

// ---------- S6: nobody accepts ----------

func TestS6_NoResponderEscalatesAfterTheSearchTime(t *testing.T) {
	h := loadWorld(t)
	inc := h.report("caller-6")
	asked := map[string]bool{}
	h.until("escalated", 60, func() bool {
		for _, o := range h.w.offers {
			if o.Kind == OfFirst && !asked[o.Actor] {
				asked[o.Actor] = true
				h.choose(o.Actor, "decline")
				break
			}
		}
		return inc.State == StEscalated
	})
	if got := h.w.now.Sub(inc.Times["reported"]); got < 10*time.Minute {
		t.Errorf("escalated after %s, want the 10-minute search", got)
	}
	if len(asked) != 12 {
		t.Errorf("every community responder is asked in turn: %d asked", len(asked))
	}
	h.mustGet("agent", "M16")
	h.mustGet("caller-6", "M17")
	if h.status("amb-1") != Standby {
		t.Fatal("the ambulance stays on standby for the agent")
	}
	if _, err := h.w.Agent(h.wall, inc.ID, "dispatch", "amb-1", ""); err != nil {
		t.Fatal(err)
	}
	h.choose("amb-1", "ack")
	h.until("ambulance on scene", 80, func() bool { return h.stage("amb-1") == SgPickupReady })
	h.choose("amb-1", "picked")
	h.until("at the facility", 80, func() bool { return h.stage("amb-1") == SgAtFacility })
	h.choose("amb-1", "delivered")
	h.allAvailable()
}

func TestS6_NobodyOnDuty(t *testing.T) {
	h := loadWorld(t)
	for _, a := range h.w.actors {
		if a.Kind == KindVHT || a.Kind == KindBoda {
			if _, err := h.w.Act(h.wall, a.ID, "off"); err != nil {
				t.Fatal(err)
			}
		}
	}
	inc := h.report("caller-1")
	h.until("escalated", 30, func() bool { return inc.State == StEscalated })
	if len(inc.Contacts) != 1 || inc.Contacts[0].Msg != "M2" {
		t.Errorf("only the standby ambulance was contacted: %+v", inc.Contacts)
	}
}

// ---------- S7: the standby rider can no longer help ----------

func TestS7_ReplacementTakesOverTheStage(t *testing.T) {
	h := s1(t, "")
	h.choose("boda-1", "canthelp")
	h.mustGet("boda-1", "M14")
	o := h.offerTo("boda-3")
	if o == nil || o.Msg != "M18" || !strings.Contains(o.Text, "Replacing Boda 1") {
		t.Fatalf("boda-3 gets M18 replacing Boda 1: %+v", h.w.offers)
	}
	h.choose("boda-3", "accept")
	if h.status("boda-3") != Standby {
		t.Fatal("boda-3 now stands by")
	}
	h.choose("vht-1", "assess:boda")
	if o := h.offerTo("boda-3"); o == nil || o.Msg != "M12" {
		t.Fatalf("the replacement gets the transport alert: %+v", h.w.offers)
	}
}

func TestS7_ReplacingAFirstResponderOnTheWay(t *testing.T) {
	h := s2(t)
	h.choose("boda-2", "canthelp")
	o := h.offerTo("boda-6")
	if o == nil || o.Msg != "M18" {
		t.Fatalf("boda-6, the next nearest rider, gets M18: %+v", h.w.offers)
	}
	h.choose("boda-6", "accept")
	h.until("boda-6 on scene", 40, func() bool { return h.stage("boda-6") == SgOnScene })
	h.choose("boda-6", "assess:none") // the menu opens at the stage taken over
	h.allAvailable()
}

// ---------- S8: two incidents close together ----------

func TestS8_SharedTripAndSharedStandby(t *testing.T) {
	h := loadWorld(t)
	i1 := h.report("caller-4")
	h.mustGet("amb-3", "M2")
	h.choose("vht-4", "accept")
	if o := h.offerTo("boda-5"); o == nil || o.Msg != "M8" {
		t.Fatalf("boda-5 asked for the pick-up: %+v", h.w.offers)
	}
	i2 := h.report("caller-5")
	// R9: Ambulance 3 is nearest the second call too and already stands by.
	h.mustGet("amb-4", "M2")
	h.mustNotGet("amb-3", "M3")
	if !slices.Contains(h.standby(i2), "amb-3") || !slices.Contains(h.standby(i2), "amb-4") {
		t.Fatalf("incident 2 has both standby ambulances: %v", h.standby(i2))
	}
	o := h.offerTo("boda-5")
	if o == nil || o.Msg != "M19" {
		t.Fatalf("the pick-up becomes a shared trip (M19): %+v", h.w.offers)
	}
	h.choose("boda-5", "accept")
	h.mustGet("vht-4", "M9")
	h.mustGet("caller-5", "M5")
	h.mustGet("amb-3", "M6")
	h.mustGet("amb-4", "M6")
	h.until("VHT 4 at incident 1", 60, func() bool { return h.stage("vht-4") == SgOnScene })
	h.until("Boda 5 at incident 2", 60, func() bool { return h.stage("boda-5") == SgOnScene })
	if i1.FR != "vht-4" || i2.FR != "boda-5" {
		t.Fatalf("first responders %s %s", i1.FR, i2.FR)
	}
	h.step()
	if len(h.w.offers) != 0 {
		t.Fatalf("once both are on scene nobody is asked anything (no pick-up for a VHT already there): %+v", h.w.offers)
	}
	// Incident 2 confirms first: it gets the standby ambulance nearest it
	// (Ambulance 3); Ambulance 4 stays on standby for incident 1.
	h.choose("boda-5", "assess:ambulance")
	if o := h.offerTo("amb-3"); o == nil || o.Msg != "M11" || o.Incident != i2.ID {
		t.Fatalf("amb-3 dispatched to incident 2: %+v", h.w.offers)
	}
	h.choose("amb-3", "ack")
	if !slices.Contains(h.standby(i1), "amb-4") {
		t.Fatalf("Ambulance 4 now stands by for incident 1: %v", h.standby(i1))
	}
	h.mustNotGet("amb-4", "M14")
	h.choose("vht-4", "assess:boda")
	if o := h.offerTo("boda-1"); o == nil && h.offerTo("boda-4") == nil {
		t.Fatalf("boda transport for incident 1 goes to the next nearest Available rider: %+v", h.w.offers)
	}
	h.mustGet("amb-4", "M14")
}

func (h *harness) standby(inc *Incident) []string {
	var out []string
	for _, j := range h.w.jobsFor(inc.ID, RoleStandby) {
		out = append(out, j.Actor)
	}
	return out
}

// ---------- The answer window ----------

// A request gives its actor 5 minutes of real time, whatever the pace: the
// clock runs at real time while a request waits for an answer, and at the
// pace while people travel.
func TestAnswerWindowIsFiveRealMinutes(t *testing.T) {
	h := loadWorld(t)
	inc := h.report("caller-1")
	if h.w.effectivePace() != 1 {
		t.Fatalf("the clock runs at x%v while VHT 1 is asked, want real time", h.w.effectivePace())
	}
	start, simStart := h.wall, h.w.now
	h.until("VHT 1's request lapses", 400, func() bool { return h.offerTo("vht-1") == nil })
	if got := h.wall.Sub(start); got < 5*time.Minute || got > 5*time.Minute+2*time.Second {
		t.Errorf("VHT 1 had %s of real time to answer, want 5 minutes", got)
	}
	if got := h.w.now.Sub(simStart); got < 5*time.Minute || got > 5*time.Minute+2*time.Second {
		t.Errorf("the timeline shows %s for the wait, want the same 5 minutes", got)
	}
	if o := h.offerTo("boda-1"); o == nil || o.Incident != inc.ID {
		t.Fatalf("only then is the next nearest asked: %+v", h.w.offers)
	}
	h.choose("boda-1", "accept")
	if h.w.effectivePace() != 30 {
		t.Fatalf("with nobody asked, the clock runs at the pace: x%v", h.w.effectivePace())
	}
}

// ---------- Channels ----------

func TestFeaturePhonePushThenSMSFallback(t *testing.T) {
	h := loadWorld(t)
	h.device("vht-1", Feature)
	h.report("caller-1")
	o := h.offerTo("vht-1")
	if !o.Push {
		t.Fatal("a feature phone gets a USSD push")
	}
	start := h.wall
	h.until("the USSD session lapses", 200, func() bool { return !o.Push })
	if got := h.wall.Sub(start); got < 2*time.Minute || got > 2*time.Minute+2*time.Second {
		t.Errorf("the push lasted %s of real time, want the 2-minute lifetime", got)
	}
	if !h.got("vht-1", "M3") || h.offerTo("vht-1") == nil {
		t.Fatal("the SMS fallback follows, inside the 5-minute response window")
	}
	if _, err := h.w.SMS(h.wall, "vht-1", "1"); err != nil {
		t.Fatal(err)
	}
	if h.status("vht-1") != Engaged {
		t.Fatal("an SMS reply code accepts")
	}
}

func TestStageMenuOpensAtTheStage(t *testing.T) {
	h := s1(t, "feature")
	_, text, end, err := h.w.USSD(h.wall, "vht-1", "", "")
	if err != nil || end || !strings.Contains(text, "Ambulance needed") {
		t.Fatalf("the VHT on scene dials straight into the assessment: %q", text)
	}
	_, text, _, _ = h.w.USSD(h.wall, "boda-1", "", "")
	if !strings.Contains(text, "Standby") || !strings.Contains(text, "I can no longer help") {
		t.Fatalf("the standby rider's menu: %q", text)
	}
}

func TestSnapshotMasksNumbers(t *testing.T) {
	h := s1(t, "")
	v := h.w.Snapshot(h.wall)
	for _, a := range v.Actors {
		for _, m := range a.Inbox {
			if strings.Contains(m.Text, "+256772000") {
				t.Fatalf("a full number in %s's inbox: %s", a.ID, m.Text)
			}
		}
	}
	if strings.Contains(v.Incidents[0].CallerPhone, "772000") {
		t.Fatal(v.Incidents[0].CallerPhone)
	}
}
