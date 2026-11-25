package ems

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

// Kind is an actor's kind.
type Kind string

// The kinds of actor (design: Actors).
const (
	KindCaller    Kind = "caller"
	KindVHT       Kind = "vht"
	KindBoda      Kind = "boda"
	KindAmbulance Kind = "ambulance"
	KindAgent     Kind = "agent"
)

// Device is the phone an actor carries. It changes how messages are
// delivered, never what happens.
type Device string

// Devices.
const (
	Feature Device = "feature" // USSD and SMS
	Smart   Device = "smart"   // the Sauti app; for an ambulance, the crew screen
)

// Status is an actor's status (design: Actor statuses).
type Status string

// Statuses.
const (
	Available   Status = "available"
	Notified    Status = "notified"
	Standby     Status = "standby"
	Engaged     Status = "engaged"
	Unavailable Status = "unavailable"
)

// Incident states (design: Incident lifecycle).
const (
	StReported     = "reported"
	StFinding      = "finding_responder"
	StAccepted     = "responder_accepted"
	StAssessing    = "assessing"
	StAmbulance    = "ambulance_dispatched"
	StBodaTransfer = "boda_transport"
	StNoTransport  = "no_transport_needed"
	StEscalated    = "escalated"
	StClosed       = "closed"
)

// Job roles: what an actor does for one incident.
const (
	RoleFirst     = "first"     // first responder: a VHT or a boda rider
	RolePickup    = "pickup"    // a boda rider bringing the VHT (S3, S8)
	RoleStandby   = "standby"   // a standby boda rider (S1) or ambulance
	RoleTransport = "transport" // a boda rider taking the victim to a facility
	RoleAmbulance = "ambulance" // a dispatched ambulance
)

// Job stages. The stage decides the menu an actor sees (R10) and where the
// simulation moves them; a replacement takes over the stage (R11).
const (
	SgWalking      = "walking"      // a VHT on foot to the victim
	SgWaitPickup   = "wait_pickup"  // a VHT waiting for the boda rider
	SgRiding       = "riding"       // a VHT on the boda rider's motorcycle
	SgGoing        = "going"        // a boda first responder riding to the victim
	SgQueued       = "queued"       // shared trip: the second incident, after the drop-off
	SgOnScene      = "on_scene"     // with the victim, assessing (M10)
	SgWithVictim   = "with_victim"  // assessed; staying until the handover
	SgToVHT        = "to_vht"       // a pick-up rider going to the VHT
	SgCarrying     = "carrying_vht" // a pick-up rider with the VHT on board
	SgWaiting      = "waiting"      // a pick-up rider waiting on scene (S3)
	SgStandby      = "standby"      // ready, not moving
	SgToVictim     = "to_victim"    // a transport rider or ambulance on the way
	SgMobilising   = "mobilising"   // an ambulance getting ready to leave
	SgLoading      = "loading"      // helping the victim on board
	SgPickupReady  = "pickup_ready" // an ambulance on scene: the crew confirms the pick-up
	SgTransporting = "transporting" // the victim on board, to the facility
	SgAtFacility   = "at_facility"  // arrived: the transporting actor confirms delivery (M15)
)

// Offer kinds: a request waiting for an answer.
const (
	OfFirst     = "first"     // M3
	OfPickup    = "pickup"    // M8
	OfShared    = "shared"    // M19
	OfDispatch  = "dispatch"  // M11
	OfTransport = "transport" // M12
	OfStandby   = "standby"   // M18: a replacement standby unit
)

// Assessment results (M10).
const (
	AssessAmbulance = "ambulance"
	AssessBoda      = "boda" // a VHT asks for boda transport
	AssessSelf      = "self" // a boda first responder transports the victim himself
	AssessNone      = "none"
)

// Actor is a person (or an ambulance crew) in the world.
type Actor struct {
	ID     string
	Label  string
	Kind   Kind
	Device Device
	phone  string // E.164: shown masked outside the package
	Home   Point  // a VHT's home, a rider's stage, an ambulance's base, a caller's place
	Base   string // an ambulance's station name
	Pos    Point  // where they are
	// CheckIn is where the platform believes a feature phone is: its
	// registered base, moved by a USSD check-in. A smartphone's location
	// is its live GPS.
	CheckIn Point
	OnDuty  bool
	carrier string // the actor carrying this one (a VHT on a boda)
}

// Phone is the actor's number, masked to its last three digits: the
// numbers are synthetic, and the page still tells who is who.
func (a *Actor) Phone() string { return MaskPhone(a.phone) }

// MaskPhone hides all but the last three digits of a synthetic number.
func MaskPhone(e164 string) string {
	if len(e164) < 6 {
		return "[number]"
	}
	return e164[:4] + " ••• ••" + e164[len(e164)-3:len(e164)-2] + " " + e164[len(e164)-2:]
}

// Job is an actor's part in one incident.
type Job struct {
	Actor    string    `json:"actor"`
	Incident string    `json:"incident"`
	Role     string    `json:"role"`
	Stage    string    `json:"stage"`
	Since    time.Time `json:"since"`
	until    time.Time // the end of a timed stage (mobilising, loading, boarding)
	vht      string    // a pick-up job: the VHT to collect
	partner  string    // a shared trip: the next incident after the drop-off
	replaced string    // the actor this one replaces
}

// Offer is a request waiting for an actor's answer.
type Offer struct {
	ID       int       `json:"id"`
	Actor    string    `json:"actor"`
	Incident string    `json:"incident"`
	Kind     string    `json:"kind"`
	Msg      string    `json:"msg"` // the catalogue ID: M3, M8, M11, M12, M18, M19
	Title    string    `json:"title"`
	Text     string    `json:"text"`
	Options  []Option  `json:"options"`
	Sent     time.Time `json:"sent"`
	Deadline time.Time `json:"deadline"`
	Push     bool      `json:"push"` // a feature phone's USSD push is still open
	pushEnds time.Time
	role     string // M18: the role taken over
	stage    string // M18: the stage taken over
	replaces string // M18: the actor replaced
	mode     string // M3: the mode the R2 decision chose (walk, boda, pickup)
	partner  string // M19: the second incident
	sms      bool   // the SMS fallback has been sent
}

// Option is one numbered choice on a menu or a prompt.
type Option struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	act   string
}

// Contact is one actor contacted for an incident and their answer, for the
// timeline and the agent's record (M16).
type Contact struct {
	Actor  string    `json:"actor"`
	Label  string    `json:"label"`
	Msg    string    `json:"msg"`
	Role   string    `json:"role"`
	At     time.Time `json:"at"`
	Answer string    `json:"answer"` // waiting, accepted, declined, no_answer, acknowledged, withdrawn, sent
	AnsAt  time.Time `json:"answeredAt,omitzero"`
	DistM  float64   `json:"distM"`
	offer  int
}

// Event is one line of an incident's timestamped timeline.
type Event struct {
	At    time.Time `json:"at"`
	Kind  string    `json:"kind"`
	Text  string    `json:"text"`
	Rule  string    `json:"rule,omitempty"`
	Msg   string    `json:"msg,omitempty"`
	Actor string    `json:"actor,omitempty"`
}

// Escalation is a case handed to the human agent (R12).
type Escalation struct {
	At      time.Time `json:"at"`
	Reason  string    `json:"reason"`
	Outcome string    `json:"outcome,omitempty"`
	Calls   []string  `json:"calls"`
}

// Incident is one emergency.
type Incident struct {
	ID         string
	Ref        string
	Type       string
	Place      string
	At         Point
	Caller     string
	Via        string // ussd, app
	State      string
	FR         string // the first responder
	Mode       string // walk (S1), boda (S2), pickup (S3), shared (S8)
	Pickup     string // the boda rider bringing the VHT
	Transport  string // the boda rider taking the victim
	Ambulance  string // the ambulance dispatched
	Assessment string
	Facility   string
	Victim     Point  // where the victim is
	carriedBy  string // the actor transporting the victim
	Linked     string // a shared trip's other incident
	Escalation *Escalation
	Timeline   []Event
	Contacts   []Contact
	Times      map[string]time.Time
	declined   map[string]bool // role|actor: not offered this incident again
	search     time.Time       // when the search for help started
	recheck    time.Time       // the next standby-expiry re-check
	hadStandby map[Kind]bool   // a standby unit of this kind was in place (a later one replaces it)
	needBoda   bool            // R4: a standby boda rider is kept (S1)
}

func (inc *Incident) open() bool { return inc.State != StClosed }

// decided: the assessment result is in, or the agent has the case; no new
// standby unit is needed for it.
func (inc *Incident) decided() bool { return inc.Assessment != "" || !inc.open() }

// Message is one message sent, on one channel.
type Message struct {
	Seq      int       `json:"seq"`
	ID       string    `json:"id"` // M1..M19, or "" for a platform note
	To       string    `json:"to"`
	Channel  string    `json:"channel"` // sms, app, ussd, screen
	Title    string    `json:"title,omitempty"`
	Text     string    `json:"text"`
	At       time.Time `json:"at"`
	Incident string    `json:"incident,omitempty"`
}

// World is one run of the simulated world: its actors, incidents, timers and
// messages, behind one lock.
type World struct {
	mu   sync.Mutex
	cfg  Config
	geo  Geo
	now  time.Time // simulated
	wall time.Time // the real time now was last advanced at
	pace float64
	run  int

	actors    []*Actor
	byID      map[string]*Actor
	incidents []*Incident
	jobs      []*Job
	offers    []*Offer
	msgs      []Message
	seq       int
	offerSeq  int
	incSeq    int
	feed      []FeedItem
	sessions  map[string]*session
}

// FeedItem is one line of the activity feed: an event or a message.
type FeedItem struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"` // event, message
	Incident string    `json:"incident,omitempty"`
	Ref      string    `json:"ref,omitempty"`
	Msg      string    `json:"msg,omitempty"`
	Channel  string    `json:"channel,omitempty"`
	To       string    `json:"to,omitempty"`
	Text     string    `json:"text"`
	Rule     string    `json:"rule,omitempty"`
}

const maxMessages, maxFeed, maxIncidents = 3000, 1500, 40

// New builds a world from the configuration, at the wall time given.
func New(cfg Config, geo Geo, wall time.Time) *World {
	w := &World{cfg: cfg, geo: geo}
	w.reset(wall)
	return w
}

func (w *World) reset(wall time.Time) {
	w.now, w.wall, w.pace = wall.UTC().Truncate(time.Second), wall, w.cfg.Sim.Pace
	w.run++
	w.actors, w.byID = nil, map[string]*Actor{}
	w.incidents, w.jobs, w.offers, w.msgs, w.feed = nil, nil, nil, nil, nil
	w.seq, w.offerSeq, w.incSeq = 0, 0, 0
	w.sessions = map[string]*session{}
	bases := map[string]Base{}
	for _, b := range w.cfg.Bases {
		bases[b.ID] = b
	}
	for _, s := range w.cfg.Actors {
		a := &Actor{ID: s.ID, Label: s.Label, Kind: s.Kind, Device: s.Device, phone: s.Phone, OnDuty: true}
		switch s.Kind {
		case KindCaller:
			l, _ := w.geo.landmark(s.Landmark)
			a.Home = l.Point
		case KindAmbulance:
			a.Home, a.Base = bases[s.Base].Point, bases[s.Base].Name
		case KindVHT, KindBoda:
			a.Home = *s.Home
		}
		a.Pos, a.CheckIn = a.Home, a.Home
		w.actors = append(w.actors, a)
		w.byID[a.ID] = a
	}
}

// Reset erases the run and starts again from the configuration.
func (w *World) Reset(wall time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reset(wall)
}

// advance moves simulated time on to the wall time given, at the effective
// pace.
func (w *World) advance(wall time.Time) time.Duration {
	if wall.Before(w.wall) {
		return 0
	}
	d := time.Duration(float64(wall.Sub(w.wall)) * w.effectivePace())
	w.wall = wall
	w.now = w.now.Add(d)
	return d
}

// effectivePace is the pace the clock runs at now: real time (x1) while any
// request waits for a person's answer, so every answer window (M3, M8, M11,
// M12, M18, M19) lasts as long in real time as it says; the chosen pace
// otherwise, while people travel. One clock keeps every timestamp
// consistent: a 5-minute wait shows as 5 minutes on the timeline.
func (w *World) effectivePace() float64 {
	if len(w.offers) > 0 {
		return 1
	}
	return w.pace
}

// SetPace changes the simulation speed from now on.
func (w *World) SetPace(wall time.Time, pace float64) error {
	if !slices.Contains(Paces, pace) {
		return fmt.Errorf("pace %v is not one of %v", pace, Paces)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.advance(wall)
	w.pace = pace
	return nil
}

// ---------- Lookups ----------

func (w *World) actor(id string) *Actor { return w.byID[id] }

func (w *World) incident(id string) *Incident {
	for _, inc := range w.incidents {
		if inc.ID == id {
			return inc
		}
	}
	return nil
}

func (w *World) jobsOf(actor string) []*Job {
	var out []*Job
	for _, j := range w.jobs {
		if j.Actor == actor {
			out = append(out, j)
		}
	}
	return out
}

func (w *World) job(actor, incident, role string) *Job {
	for _, j := range w.jobs {
		if j.Actor == actor && j.Incident == incident && (role == "" || j.Role == role) {
			return j
		}
	}
	return nil
}

func (w *World) jobsFor(incident, role string) []*Job {
	var out []*Job
	for _, j := range w.jobs {
		if j.Incident == incident && (role == "" || j.Role == role) {
			out = append(out, j)
		}
	}
	return out
}

func (w *World) offersOf(actor string) []*Offer {
	var out []*Offer
	for _, o := range w.offers {
		if o.Actor == actor {
			out = append(out, o)
		}
	}
	return out
}

func (w *World) offersFor(incident, kind string) []*Offer {
	var out []*Offer
	for _, o := range w.offers {
		if o.Incident == incident && (kind == "" || o.Kind == kind) {
			out = append(out, o)
		}
	}
	return out
}

func (w *World) dropJob(j *Job) {
	w.jobs = slices.DeleteFunc(w.jobs, func(x *Job) bool { return x == j })
}

func (w *World) dropOffer(o *Offer) {
	w.offers = slices.DeleteFunc(w.offers, func(x *Offer) bool { return x == o })
}

// status is an actor's status: Engaged before Notified before Standby.
func (w *World) status(a *Actor) Status {
	if a.Kind == KindCaller || a.Kind == KindAgent {
		return Available
	}
	jobs := w.jobsOf(a.ID)
	for _, j := range jobs {
		if j.Role != RoleStandby {
			return Engaged
		}
	}
	if len(w.offersOf(a.ID)) > 0 {
		return Notified
	}
	if len(jobs) > 0 {
		return Standby
	}
	if !a.OnDuty {
		return Unavailable
	}
	return Available
}

// located is where the platform believes an actor is: a smartphone's live
// GPS, or a feature phone's registered base or last check-in (approximate).
func (a *Actor) located() Point {
	if a.Device == Smart {
		return a.Pos
	}
	return a.CheckIn
}

// DistanceM is the straight-line distance in metres (haversine).
func DistanceM(a, b Point) float64 {
	const r = 6371000
	rad := func(d float64) float64 { return d * math.Pi / 180 }
	dLat, dLon := rad(b.Lat-a.Lat), rad(b.Lon-a.Lon)
	s := math.Pow(math.Sin(dLat/2), 2) + math.Cos(rad(a.Lat))*math.Cos(rad(b.Lat))*math.Pow(math.Sin(dLon/2), 2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(s)))
}

// ranked lists actors by distance from p, nearest first; ties by ID, so a
// run is repeatable.
func ranked(as []*Actor, p Point) []*Actor {
	out := slices.Clone(as)
	slices.SortStableFunc(out, func(a, b *Actor) int {
		da, db := DistanceM(a.located(), p), DistanceM(b.located(), p)
		switch {
		case da < db:
			return -1
		case da > db:
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// pick lists the actors of a kind whose status is one of those given.
func (w *World) pick(kind Kind, statuses ...Status) []*Actor {
	var out []*Actor
	for _, a := range w.actors {
		if a.Kind == kind && slices.Contains(statuses, w.status(a)) {
			out = append(out, a)
		}
	}
	return out
}

func (w *World) agent() *Actor {
	for _, a := range w.actors {
		if a.Kind == KindAgent {
			return a
		}
	}
	return nil
}

// km formats a distance for a message: 220 m, 1.4 km.
func km(m float64) string {
	if m < 1000 {
		return fmt.Sprintf("%d m", int(math.Round(m/10)*10))
	}
	return fmt.Sprintf("%.1f km", m/1000)
}

// nearestFacility is the health facility nearest p.
func (w *World) nearestFacility(p Point) Place {
	best, bestD := w.geo.Facilities[0], math.Inf(1)
	for _, f := range w.geo.Facilities {
		if d := DistanceM(p, f.Point); d < bestD {
			best, bestD = f, d
		}
	}
	return best
}

func (w *World) facility(id string) Place {
	for _, f := range w.geo.Facilities {
		if f.ID == id {
			return f
		}
	}
	return w.geo.Facilities[0]
}

// nearestLandmark names a GPS fix: the landmark nearest it.
func (w *World) nearestLandmark(p Point) Place {
	var best Place
	bestD := math.Inf(1)
	for _, l := range w.geo.Landmarks {
		if d := DistanceM(p, l.Point); d < bestD {
			best, bestD = l, d
		}
	}
	return best
}
