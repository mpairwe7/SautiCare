package ems

import (
	"fmt"
	"math"
	"slices"
	"time"
)

// The simulated world: each tick moves simulated time on at the pace, runs
// the timers (response and acknowledgement timeouts, USSD sessions, the
// search before escalation, the standby expiry) and moves everyone along
// straight lines at their speed (the design's distance measure for the
// demo). Arriving somewhere moves a job to its next stage.

// Tick advances the world to the wall time given.
func (w *World) Tick(wall time.Time) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick(wall)
}

func (w *World) tick(wall time.Time) {
	dt := w.advance(wall)
	w.timers()
	w.stages()
	if dt > 0 {
		w.move(dt)
	}
	w.cover(KindAmbulance)
	w.cover(KindBoda)
}

func (w *World) timers() {
	for _, o := range slices.Clone(w.offers) {
		if !slices.Contains(w.offers, o) {
			continue // ended by an earlier answer this tick
		}
		if o.Push && !w.now.Before(o.pushEnds) {
			o.Push = false
			if !o.sms {
				o.sms = true
				w.deliver(Message{ID: o.Msg, To: o.Actor, Channel: "sms", Text: o.Text + " " + optionWords(o.Options) + ". Reply by SMS with the number.", Incident: o.Incident})
			}
		}
		if !w.now.Before(o.Deadline) {
			_ = w.answer(o, "timeout")
		}
	}
	for _, inc := range w.incidents {
		if !inc.open() {
			continue
		}
		search := w.cfg.Params.SearchBeforeEscalation.Duration
		switch {
		case inc.Escalation != nil:
		case inc.FR == "" && w.now.Sub(inc.search) >= search:
			who := "No community responder accepted or was available"
			if inc.Assessment != "" || inc.Times["accepted"] != (time.Time{}) {
				who = "No replacement responder accepted or was available"
			}
			w.escalate(inc, fmt.Sprintf("%s after %s of searching", who, mins(search)))
		case inc.Mode == "pickup" && inc.Pickup == "" && inc.Assessment == "" && w.firstStage(inc) == SgWaitPickup && w.now.Sub(inc.search) >= search:
			w.escalate(inc, fmt.Sprintf("No boda rider accepted to bring %s after %s of searching", w.label(inc.FR), mins(search)))
		case inc.FR == "" && inc.State == StFinding:
			w.findResponder(inc) // someone may have become Available
		case inc.FR == "":
			if a := w.actor(lastFRKind(inc, w)); a != nil {
				w.replaceFirst(inc, a.Kind, a.Label)
			}
		case inc.Mode == "pickup" && inc.Pickup == "" && w.firstStage(inc) == SgWaitPickup:
			w.requestPickup(inc, "")
		}
		if inc.open() && inc.Assessment == "" && inc.FR != "" && !inc.recheck.IsZero() && !w.now.Before(inc.recheck) {
			inc.recheck = w.now.Add(w.cfg.Params.StandbyExpiry.Duration)
			fr := w.actor(inc.FR)
			t := fmt.Sprintf("Sauti: no assessment yet for the incident at %s. Please report it now (dial %s) or choose I can no longer help.", inc.Place, Code)
			w.send(fr, "", inc, t, "Assessment still needed", t, false)
			w.event(inc, "recheck", "", "", fr.ID, fmt.Sprintf("No assessment after %s on standby: re-checked with %s", mins(w.cfg.Params.StandbyExpiry.Duration), fr.Label))
		}
	}
}

// lastFRKind is the first responder who last held the incident, for the
// replacement's kind.
func lastFRKind(inc *Incident, w *World) string {
	for i := len(inc.Contacts) - 1; i >= 0; i-- {
		c := inc.Contacts[i]
		if c.Role == RoleFirst && c.Answer == "accepted" {
			return c.Actor
		}
	}
	return ""
}

func (w *World) firstStage(inc *Incident) string {
	if j := w.job(inc.FR, inc.ID, RoleFirst); j != nil {
		return j.Stage
	}
	return ""
}

// speed is how fast an actor moves, in metres per second.
func (w *World) speed(a *Actor) float64 {
	kmh := w.cfg.Sim.WalkKMH
	switch a.Kind {
	case KindBoda:
		kmh = w.cfg.Sim.BodaKMH
	case KindAmbulance:
		kmh = w.cfg.Sim.AmbulanceKMH
	case KindCaller, KindAgent:
		return 0
	}
	return kmh / 3.6
}

// target is where an actor is heading now, and what arriving does.
func (w *World) target(a *Actor) (Point, func(), bool) {
	if a.carrier != "" {
		return Point{}, nil, false
	}
	jobs := w.jobsOf(a.ID)
	// A shared trip: the pick-up comes before the second incident.
	slices.SortStableFunc(jobs, func(x, y *Job) int { return order(x) - order(y) })
	for _, j := range jobs {
		inc := w.incident(j.Incident)
		if inc == nil {
			continue
		}
		if !j.until.IsZero() && w.now.Before(j.until) {
			return Point{}, nil, false // a timed stage: boarding, loading, getting ready
		}
		switch j.Role {
		case RoleFirst:
			switch j.Stage {
			case SgWalking, SgGoing:
				return inc.Victim, func() { w.arriveFirst(a, inc, j) }, true
			}
		case RolePickup:
			switch j.Stage {
			case SgToVHT:
				v := w.actor(j.vht)
				if v == nil {
					continue
				}
				return v.Pos, func() { w.collectVHT(a, v, inc, j) }, true
			case SgCarrying:
				return inc.Victim, func() { w.dropVHT(a, inc, j) }, true
			}
		case RoleTransport:
			switch j.Stage {
			case SgToVictim:
				return inc.Victim, func() {
					j.Stage, j.until, j.Since = SgLoading, w.now.Add(w.cfg.Sim.BodaOnScene.Duration), w.now
					w.stamp(inc, "transport_on_scene")
					w.event(inc, "on_scene", "", "", a.ID, a.Label+" reached the victim")
				}, true
			case SgTransporting:
				return w.facility(inc.Facility).Point, func() { w.atFacility(a, inc, j) }, true
			}
		case RoleAmbulance:
			switch j.Stage {
			case SgToVictim:
				return inc.Victim, func() { w.ambulanceOnScene(a, inc, j) }, true
			case SgTransporting:
				return w.facility(inc.Facility).Point, func() { w.atFacility(a, inc, j) }, true
			}
		}
		if j.Role != RoleStandby {
			return Point{}, nil, false // waiting where they are
		}
	}
	if len(jobs) > 0 || a.Pos == a.Home {
		return Point{}, nil, false
	}
	return a.Home, func() {}, true // back home, to the stage or the base
}

func order(j *Job) int {
	switch {
	case j.Role == RolePickup:
		return 0
	case j.Stage == SgQueued:
		return 2
	}
	return 1
}

func (w *World) move(dt time.Duration) {
	for _, a := range w.actors {
		to, arrive, ok := w.target(a)
		if !ok {
			continue
		}
		if arrive == nil {
			continue
		}
		step := w.speed(a) * dt.Seconds()
		d := DistanceM(a.Pos, to)
		if d <= step || d < 1 {
			a.Pos = to
			if a.Device == Feature && a.Pos == a.Home {
				a.CheckIn = a.Home
			}
			arrive()
		} else {
			f := step / d
			a.Pos = Point{a.Pos.Lat + (to.Lat-a.Pos.Lat)*f, a.Pos.Lon + (to.Lon-a.Pos.Lon)*f}
		}
	}
	// Passengers ride with their carrier; a victim on board too.
	for _, a := range w.actors {
		if c := w.actor(a.carrier); c != nil {
			a.Pos = c.Pos
		}
	}
	for _, inc := range w.incidents {
		if c := w.actor(inc.carriedBy); c != nil && inc.open() {
			inc.Victim = c.Pos
		}
	}
}

// ---------- Arrivals ----------

func (w *World) arriveFirst(a *Actor, inc *Incident, j *Job) {
	j.Since = w.now
	if inc.Assessment != "" {
		j.Stage = SgWithVictim // a replacement: the assessment is already in
		w.event(inc, "on_scene", "R11", "", a.ID, a.Label+" reached the victim and stays until the handover")
		return
	}
	j.Stage = SgOnScene
	w.stamp(inc, "on_scene")
	w.event(inc, "on_scene", "", "", a.ID, fmt.Sprintf("%s is with the victim, %s after the report: assessing (M10 on %s)",
		a.Label, mins(w.now.Sub(inc.Times["reported"]).Round(time.Second)), Code))
}

func (w *World) collectVHT(b, v *Actor, inc *Incident, j *Job) {
	j.Stage, j.Since, j.until = SgCarrying, w.now, w.now.Add(w.cfg.Sim.Boarding.Duration)
	v.carrier = b.ID
	if vj := w.job(v.ID, inc.ID, RoleFirst); vj != nil {
		vj.Stage, vj.Since = SgRiding, w.now
	}
	w.stamp(inc, "vht_picked_up")
	w.event(inc, "pickup", "", "", b.ID, b.Label+" picked up "+v.Label)
}

func (w *World) dropVHT(b *Actor, inc *Incident, j *Job) {
	v := w.actor(j.vht)
	if v != nil {
		v.carrier, v.Pos = "", inc.Victim
		if v.Device == Feature {
			v.CheckIn = v.Pos
		}
		if vj := w.job(v.ID, inc.ID, RoleFirst); vj != nil {
			w.arriveFirst(v, inc, vj)
		}
	}
	if j.partner != "" {
		w.dropJob(j)
		inc.Pickup = ""
		w.event(inc, "shared", "R13", "", b.ID, b.Label+" dropped "+w.label(j.vht)+" and rides on to the second incident")
		if i2 := w.incident(j.partner); i2 != nil {
			if fj := w.job(b.ID, i2.ID, RoleFirst); fj != nil {
				fj.Stage, fj.Since = SgGoing, w.now
			}
		}
		return
	}
	j.Stage, j.Since = SgWaiting, w.now
	w.event(inc, "pickup", "", "", b.ID, b.Label+" dropped "+w.label(j.vht)+" at the incident and waits on scene")
}

// stages ends the timed stages whose time is up: an ambulance getting ready
// leaves; a boda rider who has helped the victim on leaves for the facility,
// releasing the first responder.
func (w *World) stages() {
	for _, j := range slices.Clone(w.jobs) {
		if j.until.IsZero() || w.now.Before(j.until) {
			continue
		}
		a, inc := w.actor(j.Actor), w.incident(j.Incident)
		if a == nil || inc == nil || !inc.open() {
			continue
		}
		switch {
		case j.Role == RoleAmbulance && j.Stage == SgMobilising:
			j.Stage, j.Since, j.until = SgToVictim, w.now, time.Time{}
			w.stamp(inc, "ambulance_left")
			w.event(inc, "ambulance", "", "", a.ID, fmt.Sprintf("%s left %s, %s from the victim", a.Label, a.Base, km(DistanceM(a.Pos, inc.Victim))))
		case j.Role == RoleTransport && j.Stage == SgLoading:
			w.handover(inc, a)
			j.Stage, j.Since, j.until = SgTransporting, w.now, time.Time{}
			w.stamp(inc, "victim_picked_up")
			w.event(inc, "transport", "", "", a.ID, a.Label+" is taking the victim to "+w.facility(inc.Facility).Name)
		case j.Role == RolePickup && j.Stage == SgCarrying:
			j.until = time.Time{} // boarded
		}
	}
}

func (w *World) ambulanceOnScene(a *Actor, inc *Incident, j *Job) {
	j.Stage, j.Since = SgPickupReady, w.now
	w.stamp(inc, "ambulance_on_scene")
	w.event(inc, "on_scene", "", "", a.ID, fmt.Sprintf("%s reached the victim, %s after the report: the crew confirms the pick-up",
		a.Label, mins(w.now.Sub(inc.Times["reported"]).Round(time.Second))))
}

func (w *World) atFacility(a *Actor, inc *Incident, j *Job) {
	j.Stage, j.Since = SgAtFacility, w.now
	w.stamp(inc, "at_facility")
	f := w.facility(inc.Facility)
	w.event(inc, "facility", "", "M15", a.ID, a.Label+" reached "+f.Name+": confirms the delivery (M15)")
	t := fmt.Sprintf("1 Victim delivered to %s. Dial %s to confirm.", f.Name, Code)
	w.send(a, "M15", inc, t, "Confirm the delivery", "Confirm the victim delivered to "+f.Name, false)
}

// ETA is the time an actor needs to reach a point at their speed.
func (w *World) eta(a *Actor, p Point) time.Duration {
	s := w.speed(a)
	if s <= 0 {
		return 0
	}
	return time.Duration(DistanceM(a.Pos, p) / s * float64(time.Second)).Round(time.Second)
}

// moving reports where an actor is heading, for the map.
func (w *World) moving(a *Actor) (Point, bool) {
	to, arrive, ok := w.target(a)
	if !ok || arrive == nil || math.IsNaN(to.Lat) {
		return Point{}, false
	}
	return to, true
}
