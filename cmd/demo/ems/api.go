package ems

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
)

// The world's public face: the page's actions, each taken at the wall time
// given, and the snapshot it renders. Numbers leave masked.

// Presets of phone types for a run (design: Instructions for building
// agents, the phone combinations to demonstrate).
var Presets = map[string]func(Kind) (Device, bool){
	"config":  func(Kind) (Device, bool) { return "", false },
	"feature": func(Kind) (Device, bool) { return Feature, true },
	"smart":   func(Kind) (Device, bool) { return Smart, true },
	// The design's mixed example: caller on a smartphone, VHT on a feature
	// phone, boda rider and ambulance crew on smartphones.
	"mixed": func(k Kind) (Device, bool) {
		if k == KindVHT {
			return Feature, true
		}
		return Smart, true
	},
}

// ResetWith starts the run again with a preset of phone types.
func (w *World) ResetWith(wall time.Time, preset string) error {
	p, ok := Presets[preset]
	if !ok {
		return refuse("unknown phone preset %q", preset)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reset(wall)
	for _, a := range w.actors {
		if d, ok := p(a.Kind); ok && a.Kind != KindAgent {
			a.Device = d
		}
	}
	return nil
}

// Report is a smartphone's emergency button: the type, and the phone's GPS.
func (w *World) Report(wall time.Time, callerID, typ string) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick(wall)
	a := w.actor(callerID)
	if a == nil || a.Kind != KindCaller {
		return "", refuse("unknown caller")
	}
	if a.Device != Smart {
		return "", refuse("%s has a feature phone: dial %s.", a.Label, Code)
	}
	l := w.nearestLandmark(a.Pos)
	place := l.Name
	if ward := w.geo.wardName(l.Ward); ward != "" {
		place += ", " + ward
	}
	inc, err := w.report(a, typ, a.Pos, place+" (GPS)", "app")
	if err != nil {
		return "", err
	}
	return inc.Ref, nil
}

// Act carries out a menu option for an actor: the app's buttons.
func (w *World) Act(wall time.Time, actorID, code string) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick(wall)
	a := w.actor(actorID)
	if a == nil || a.Kind == KindAgent {
		return "", refuse("unknown actor")
	}
	ok := false
	for _, o := range w.menu(a).Options {
		ok = ok || o.act == code
	}
	if !ok {
		return "", refuse("That choice is not on %s's screen now.", a.Label)
	}
	return w.act(a, code)
}

// SetDevice changes the phone an actor carries.
func (w *World) SetDevice(wall time.Time, actorID string, d Device) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick(wall)
	a := w.actor(actorID)
	if a == nil || a.Kind == KindAgent || (d != Feature && d != Smart) {
		return refuse("unknown actor or phone type")
	}
	if a.Device == d {
		return nil
	}
	a.Device = d
	if d == Feature {
		a.CheckIn = a.Pos // they check in where they are
	}
	for _, o := range w.offersOf(a.ID) {
		o.Push = false
	}
	return nil
}

// Move puts an idle actor somewhere else on the map: a smartphone's GPS
// moving, or a feature phone checking in there.
func (w *World) Move(wall time.Time, actorID string, p Point) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick(wall)
	a := w.actor(actorID)
	if a == nil || a.Kind == KindAgent {
		return refuse("unknown actor")
	}
	if !w.inArea(p) {
		return refuse("That place is outside the demo's map.")
	}
	if len(w.jobsOf(a.ID)) > 0 || len(w.offersOf(a.ID)) > 0 || a.carrier != "" {
		return refuse("%s is busy with an incident; move them once they are free.", a.Label)
	}
	for _, inc := range w.incidents {
		if inc.open() && inc.Caller == a.ID {
			return refuse("%s's emergency is open; the caller stays with the victim.", a.Label)
		}
	}
	a.Pos, a.CheckIn = p, p
	if a.Kind != KindCaller {
		a.Home = p // their new base
	}
	return nil
}

func (w *World) inArea(p Point) bool {
	if math.IsNaN(p.Lat) || math.IsNaN(p.Lon) || math.IsInf(p.Lat, 0) || math.IsInf(p.Lon, 0) {
		return false
	}
	minLat, maxLat, minLon, maxLon := math.Inf(1), math.Inf(-1), math.Inf(1), math.Inf(-1)
	pts := []Point{}
	for _, l := range w.geo.Landmarks {
		pts = append(pts, l.Point)
	}
	for _, b := range w.cfg.Bases {
		pts = append(pts, b.Point)
	}
	for _, q := range pts {
		minLat, maxLat = math.Min(minLat, q.Lat), math.Max(maxLat, q.Lat)
		minLon, maxLon = math.Min(minLon, q.Lon), math.Max(maxLon, q.Lon)
	}
	const m = 0.004
	return p.Lat >= minLat-m && p.Lat <= maxLat+m && p.Lon >= minLon-m && p.Lon <= maxLon+m
}

// Agent carries out the human agent's action on an incident (R12):
// dispatch or release a unit, record a call or the outcome, close.
func (w *World) Agent(wall time.Time, incID, action, target, text string) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick(wall)
	inc := w.incident(incID)
	if inc == nil || !inc.open() {
		return "", refuse("That incident is no longer open.")
	}
	if inc.Escalation == nil && action != "close" {
		return "", refuse("%s has not been escalated to the agent.", inc.Ref)
	}
	ag := w.agent()
	switch action {
	case "dispatch":
		a := w.actor(target)
		if a == nil || a.Kind != KindAmbulance {
			return "", refuse("Choose an ambulance.")
		}
		if inc.Ambulance != "" || len(w.offersFor(inc.ID, OfDispatch)) > 0 {
			return "", refuse("An ambulance is already dispatched to %s.", inc.Ref)
		}
		if st := w.status(a); st != Available && st != Standby {
			return "", refuse("%s is %s.", a.Label, st)
		}
		w.stamp(inc, "dispatch_sent")
		w.event(inc, "agent", "R12", "M11", ag.ID, "The agent dispatched "+a.Label)
		w.offer(a, inc, OfDispatch, "M11", "DISPATCH: "+inc.Place, w.m11Text(inc), acknowledge, w.cfg.Params.AckTimeout.Duration,
			offerExtra{replaces: "agent", role: RoleAmbulance})
		return "M11 sent to " + a.Label + ".", nil
	case "release":
		j := w.job(target, inc.ID, RoleStandby)
		if j == nil {
			return "", refuse("That unit is not on standby for %s.", inc.Ref)
		}
		a := w.actor(target)
		w.dropJob(j)
		if len(w.jobsOf(a.ID)) == 0 && len(w.offersOf(a.ID)) == 0 {
			w.m14(a, inc)
		}
		w.event(inc, "agent", "R12", "M14", ag.ID, "The agent released "+a.Label)
		return a.Label + " released.", nil
	case "call":
		who := map[string]string{"caller": "the caller (" + w.callerPhone(inc) + ")", "responder": "the first responder (" + w.frWords(inc) + ")",
			"ems": "EMS Uganda control (912)", "facility": "the nearest health facility (" + w.nearestFacility(inc.Victim).Name + ")",
			"police": "the police (999)"}[target]
		if who == "" {
			return "", refuse("Choose whom to call.")
		}
		inc.Escalation.Calls = append(inc.Escalation.Calls, w.now.Format(time.RFC3339)+" "+who)
		w.event(inc, "agent", "R12", "", ag.ID, "The agent called "+who)
		return "Call to " + who + " recorded.", nil
	case "outcome":
		t := clean(text)
		if t == "" {
			return "", refuse("Write the outcome (letters and digits, at most 160 characters).")
		}
		inc.Escalation.Outcome = t
		w.event(inc, "agent", "R12", "", ag.ID, "Outcome recorded: "+t)
		return "Outcome recorded.", nil
	case "close":
		why := "Closed by the agent"
		if inc.Escalation != nil && inc.Escalation.Outcome != "" {
			why += ": " + inc.Escalation.Outcome
		}
		w.close(inc, why, true)
		return inc.Ref + " closed.", nil
	}
	return "", refuse("unknown action")
}

// clean keeps an agent's note short and printable, with no phone number
// (a public demo).
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(s))
	if len([]rune(s)) > 160 {
		s = string([]rune(s)[:160])
	}
	digits := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			digits++
			if digits >= 7 {
				return ""
			}
		} else if r != ' ' && r != '-' {
			digits = 0
		}
	}
	return s
}

// ---------- The snapshot ----------

// View is the whole world as the page renders it.
type View struct {
	Run        int            `json:"run"`
	Now        time.Time      `json:"now"`
	Pace       float64        `json:"pace"`      // the chosen pace
	Effective  float64        `json:"effective"` // the clock's pace now: 1 while a request waits for an answer
	Paces      []float64      `json:"paces"`
	Code       string         `json:"code"`
	Version    string         `json:"version"`
	Params     ParamsView     `json:"params"`
	Bases      []Base         `json:"bases"`
	Wards      []Place        `json:"wards"`
	Landmarks  []Place        `json:"landmarks"`
	Facilities []Place        `json:"facilities"`
	Types      []TypeView     `json:"types"`
	Actors     []ActorView    `json:"actors"`
	Incidents  []IncidentView `json:"incidents"`
	Feed       []FeedItem     `json:"feed"`
}

// TypeView is an incident type.
type TypeView struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// ParamsView is the configuration in force, durations in seconds.
type ParamsView struct {
	VHTRadiusM       float64 `json:"vhtRadiusM"`
	ResponseTimeoutS float64 `json:"responseTimeoutS"`
	AckTimeoutS      float64 `json:"ackTimeoutS"`
	SearchS          float64 `json:"searchS"`
	StandbyExpiryS   float64 `json:"standbyExpiryS"`
	PushS            float64 `json:"pushS"`
	Distance         string  `json:"distance"`
	BaselineMin      int     `json:"baselineMin"`
	BaselineMax      int     `json:"baselineMax"`
	LinkRadiusM      float64 `json:"linkRadiusM"`
	AreaRadiusM      float64 `json:"areaRadiusM"`
	WalkKMH          float64 `json:"walkKmh"`
	BodaKMH          float64 `json:"bodaKmh"`
	AmbulanceKMH     float64 `json:"ambulanceKmh"`
	MobiliseS        float64 `json:"mobiliseS"`
	BodaOnSceneS     float64 `json:"bodaOnSceneS"`
	BoardingS        float64 `json:"boardingS"`
}

// ActorView is one actor.
type ActorView struct {
	ID      string      `json:"id"`
	Label   string      `json:"label"`
	Kind    Kind        `json:"kind"`
	Device  Device      `json:"device"`
	Phone   string      `json:"phone"`
	Status  Status      `json:"status"`
	OnDuty  bool        `json:"onDuty"`
	Pos     Point       `json:"pos"`
	Home    Point       `json:"home"`
	CheckIn Point       `json:"checkIn"`
	Base    string      `json:"base,omitempty"`
	Carrier string      `json:"carrier,omitempty"`
	Heading *Point      `json:"heading,omitempty"`
	ETA     float64     `json:"etaS,omitempty"`
	Jobs    []Job       `json:"jobs"`
	Offers  []OfferView `json:"offers"`
	Menu    MenuView    `json:"menu"`
	Inbox   []Message   `json:"inbox"`
}

// OfferView is a pending request.
type OfferView struct {
	ID       int          `json:"id"`
	Actor    string       `json:"actor"`
	Incident string       `json:"incident"`
	Kind     string       `json:"kind"`
	Msg      string       `json:"msg"`
	Title    string       `json:"title"`
	Text     string       `json:"text"`
	Options  []OptionView `json:"options"`
	Sent     time.Time    `json:"sent"`
	Deadline time.Time    `json:"deadline"`
	Push     bool         `json:"push"`
	Replaces string       `json:"replaces,omitempty"`
}

// MenuView is an actor's stage-aware menu.
type MenuView struct {
	Title    string       `json:"title"`
	Text     string       `json:"text"`
	Options  []OptionView `json:"options"`
	Incident string       `json:"incident,omitempty"`
	Offer    int          `json:"offer,omitempty"`
	Stage    string       `json:"stage,omitempty"`
}

// IncidentView is one incident with its whole record.
type IncidentView struct {
	ID          string               `json:"id"`
	Ref         string               `json:"ref"`
	Type        string               `json:"type"`
	TypeLabel   string               `json:"typeLabel"`
	Place       string               `json:"place"`
	At          Point                `json:"at"`
	Victim      Point                `json:"victim"`
	Caller      string               `json:"caller"`
	CallerPhone string               `json:"callerPhone"`
	Via         string               `json:"via"`
	State       string               `json:"state"`
	FR          string               `json:"fr,omitempty"`
	Mode        string               `json:"mode,omitempty"`
	Pickup      string               `json:"pickup,omitempty"`
	Transport   string               `json:"transport,omitempty"`
	Ambulance   string               `json:"ambulance,omitempty"`
	Assessment  string               `json:"assessment,omitempty"`
	Facility    string               `json:"facility,omitempty"`
	Linked      string               `json:"linked,omitempty"`
	CarriedBy   string               `json:"carriedBy,omitempty"`
	Escalation  *Escalation          `json:"escalation,omitempty"`
	Timeline    []Event              `json:"timeline"`
	Contacts    []Contact            `json:"contacts"`
	Times       map[string]time.Time `json:"times"`
	Standby     []string             `json:"standby"`
	Offers      []OfferView          `json:"offers"`
	Jobs        []Job                `json:"jobs"`
}

func (w *World) offerView(o *Offer) OfferView {
	v := OfferView{ID: o.ID, Actor: o.Actor, Incident: o.Incident, Kind: o.Kind, Msg: o.Msg, Title: o.Title, Text: o.Text,
		Sent: o.Sent, Deadline: o.Deadline, Push: o.Push, Replaces: o.replaces}
	for _, op := range o.Options {
		v.Options = append(v.Options, OptionView{Key: op.Key, Label: op.Label, Act: fmt.Sprintf("%s:%d", op.act, o.ID)})
	}
	return v
}

func optionViews(opts []Option) []OptionView {
	out := []OptionView{}
	for _, o := range opts {
		out = append(out, OptionView{Key: o.Key, Label: o.Label, Act: o.act})
	}
	return out
}

// Snapshot is the world now, at the wall time given.
func (w *World) Snapshot(wall time.Time) View {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick(wall)
	p, s := w.cfg.Params, w.cfg.Sim
	v := View{Run: w.run, Now: w.now, Pace: w.pace, Effective: w.effectivePace(), Paces: Paces, Code: Code, Version: w.cfg.Version, Bases: w.cfg.Bases,
		Wards: w.geo.Wards, Landmarks: w.geo.Landmarks, Facilities: w.geo.Facilities,
		Params: ParamsView{VHTRadiusM: p.VHTRadiusM, ResponseTimeoutS: p.ResponseTimeout.Seconds(), AckTimeoutS: p.AckTimeout.Seconds(),
			SearchS: p.SearchBeforeEscalation.Seconds(), StandbyExpiryS: p.StandbyExpiry.Seconds(), PushS: p.USSDPushLifetime.Seconds(),
			Distance: p.Distance, BaselineMin: p.BaselineMin, BaselineMax: p.BaselineMax, LinkRadiusM: p.LinkRadiusM, AreaRadiusM: p.AreaRadiusM,
			WalkKMH: s.WalkKMH, BodaKMH: s.BodaKMH, AmbulanceKMH: s.AmbulanceKMH, MobiliseS: s.Mobilise.Seconds(),
			BodaOnSceneS: s.BodaOnScene.Seconds(), BoardingS: s.Boarding.Seconds()},
		Actors: []ActorView{}, Incidents: []IncidentView{}}
	for _, t := range Types {
		v.Types = append(v.Types, TypeView{t.ID, t.Label})
	}
	for _, a := range w.actors {
		m := w.menu(a)
		av := ActorView{ID: a.ID, Label: a.Label, Kind: a.Kind, Device: a.Device, Phone: a.Phone(), Status: w.status(a), OnDuty: a.OnDuty,
			Pos: a.Pos, Home: a.Home, CheckIn: a.CheckIn, Base: a.Base, Carrier: a.carrier, Jobs: []Job{}, Offers: []OfferView{},
			Menu:  MenuView{Title: m.Title, Text: m.Text, Options: optionViews(m.Options), Incident: m.Incident, Offer: m.Offer, Stage: m.Stage},
			Inbox: []Message{}}
		if to, ok := w.moving(a); ok {
			av.Heading = &to
			av.ETA = w.eta(a, to).Seconds()
		}
		for _, j := range w.jobsOf(a.ID) {
			av.Jobs = append(av.Jobs, *j)
		}
		for _, o := range w.offersOf(a.ID) {
			av.Offers = append(av.Offers, w.offerView(o))
		}
		n := 0
		for i := len(w.msgs) - 1; i >= 0 && n < 60; i-- {
			if w.msgs[i].To == a.ID {
				av.Inbox = append(av.Inbox, w.msgs[i])
				n++
			}
		}
		slices.Reverse(av.Inbox)
		v.Actors = append(v.Actors, av)
	}
	for i := len(w.incidents) - 1; i >= 0; i-- {
		inc := w.incidents[i]
		iv := IncidentView{ID: inc.ID, Ref: inc.Ref, Type: inc.Type, TypeLabel: typeLabel(inc.Type), Place: inc.Place, At: inc.At, Victim: inc.Victim,
			Caller: inc.Caller, CallerPhone: w.callerPhone(inc), Via: inc.Via, State: inc.State, FR: inc.FR, Mode: inc.Mode, Pickup: inc.Pickup,
			Transport: inc.Transport, Ambulance: inc.Ambulance, Assessment: inc.Assessment, Facility: inc.Facility, Linked: inc.Linked,
			CarriedBy: inc.carriedBy, Escalation: inc.Escalation, Timeline: inc.Timeline, Contacts: inc.Contacts, Times: inc.Times,
			Standby: []string{}, Offers: []OfferView{}, Jobs: []Job{}}
		for _, j := range w.jobsFor(inc.ID, "") {
			iv.Jobs = append(iv.Jobs, *j)
			if j.Role == RoleStandby {
				iv.Standby = append(iv.Standby, j.Actor)
			}
		}
		for _, o := range w.offersFor(inc.ID, "") {
			iv.Offers = append(iv.Offers, w.offerView(o))
		}
		v.Incidents = append(v.Incidents, iv)
	}
	start := max(0, len(w.feed)-250)
	v.Feed = slices.Clone(w.feed[start:])
	slices.Reverse(v.Feed)
	return v
}
