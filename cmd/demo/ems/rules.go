package ems

import (
	"fmt"
	"slices"
	"time"
)

// The dispatch rules (design: Dispatch rules R1-R13). Every function here
// runs under w.mu at w.now, and only ever offers an incident to the single
// nearest eligible actor of a role (R1): nothing is broadcast.

// ErrRefused is an action the rules do not allow now; its text is shown.
type ErrRefused struct{ Msg string }

func (e *ErrRefused) Error() string { return e.Msg }

func refuse(format string, args ...any) error { return &ErrRefused{Msg: fmt.Sprintf(format, args...)} }

// ---------- Reporting (Reported) ----------

// report opens an incident: M1 to the caller, M2 to the nearest ambulance
// (R5, R9), then the first responder (R2).
func (w *World) report(caller *Actor, typ string, at Point, place, via string) (*Incident, error) {
	if !slices.ContainsFunc(Types, func(t struct{ ID, Label string }) bool { return t.ID == typ }) {
		return nil, refuse("unknown incident type")
	}
	open := 0
	for _, inc := range w.incidents {
		if inc.open() {
			open++
		}
		if inc.open() && inc.Caller == caller.ID {
			return nil, refuse("%s already has an open emergency (%s).", caller.Label, inc.Ref)
		}
	}
	if open >= 12 {
		return nil, refuse("The demo has 12 open emergencies. Close some, or reset.")
	}
	w.incSeq++
	inc := &Incident{ID: fmt.Sprintf("inc-%d", w.incSeq), Ref: fmt.Sprintf("SC-%03d", w.incSeq), Type: typ, Place: place, At: at, Victim: at,
		Caller: caller.ID, Via: via, State: StReported, Times: map[string]time.Time{}, declined: map[string]bool{}, hadStandby: map[Kind]bool{},
		search: w.now}
	w.incidents = append(w.incidents, inc)
	if len(w.incidents) > maxIncidents {
		w.incidents = w.incidents[len(w.incidents)-maxIncidents:]
	}
	w.stamp(inc, "reported")
	how := "on USSD from a feature phone"
	if via == "app" {
		how = "in the app, with GPS"
	}
	w.event(inc, "reported", "", "", caller.ID, fmt.Sprintf("%s reported %s at %s, %s", caller.Label, inc.typeWords(), place, how))
	w.m1(inc)
	w.standbyNearest(inc, KindAmbulance)
	inc.State = StFinding
	w.findResponder(inc)
	return inc, nil
}

// ---------- Standby (R4, R5, R9) ----------

// standbyNearest puts the nearest unit of a kind on standby for an
// incident. If that unit is already on standby for another open incident,
// it covers this one too and the next nearest Available unit is also put on
// standby (R9), so the area keeps as many standby units as open incidents.
func (w *World) standbyNearest(inc *Incident, kind Kind) {
	units := ranked(append(w.pick(kind, Available), w.pick(kind, Standby)...), inc.Victim)
	if len(units) == 0 {
		w.event(inc, "standby", rule(kind), "", "", fmt.Sprintf("No %s is free to put on standby", roleWords(kind)))
		return
	}
	n := units[0]
	if w.status(n) == Standby {
		w.addStandby(n, inc, "")
		w.event(inc, "standby", "R9", "", n.ID, fmt.Sprintf("%s, the nearest %s (%s), is already on standby for another incident: it covers this one too",
			n.Label, roleWords(kind), km(DistanceM(n.located(), inc.Victim))))
		for _, u := range units[1:] {
			if w.status(u) == Available {
				w.putOnStandby(u, inc, "R9")
				return
			}
		}
		return
	}
	w.putOnStandby(n, inc, rule(kind))
}

func rule(kind Kind) string {
	if kind == KindBoda {
		return "R4"
	}
	return "R5"
}

// putOnStandby sends the standby alert (M2 or M7) and records the unit.
func (w *World) putOnStandby(u *Actor, inc *Incident, r string) {
	w.addStandby(u, inc, "")
	msg := "M2"
	if u.Kind == KindBoda {
		msg = "M7"
		w.m7(u, inc)
	} else {
		w.m2(u, inc, "")
	}
	w.contact(inc, u, msg, RoleStandby, "sent", 0)
	w.event(inc, "standby", r, msg, u.ID, fmt.Sprintf("%s put on standby, %s away", u.Label, km(DistanceM(u.located(), inc.Victim))))
}

func (w *World) addStandby(u *Actor, inc *Incident, replaced string) {
	if w.job(u.ID, inc.ID, RoleStandby) == nil {
		w.jobs = append(w.jobs, &Job{Actor: u.ID, Incident: inc.ID, Role: RoleStandby, Stage: SgStandby, Since: w.now, replaced: replaced})
	}
	inc.hadStandby[u.Kind] = true
}

// needsStandby: the incident still keeps a standby unit of the kind.
func (inc *Incident) needsStandby(kind Kind) bool {
	if inc.decided() {
		return false
	}
	if kind == KindBoda {
		return inc.needBoda && inc.FR != "" && inc.Transport == ""
	}
	return inc.Ambulance == "" // an ambulance on the way needs no standby one
}

// spare: a standby unit every undecided incident of which has another
// standby unit too, so it can cover one more.
func (w *World) spare(u *Actor) bool {
	for _, j := range w.jobsOf(u.ID) {
		if j.Role != RoleStandby {
			return false
		}
		inc := w.incident(j.Incident)
		if inc == nil || !inc.needsStandby(u.Kind) {
			continue
		}
		others := 0
		for _, o := range w.jobsFor(inc.ID, RoleStandby) {
			if o.Actor != u.ID && w.actor(o.Actor).Kind == u.Kind {
				others++
			}
		}
		if others == 0 {
			return false
		}
	}
	return true
}

// cover gives each incident that needs a standby unit of a kind and has
// none (its unit was dispatched elsewhere, went off duty or could no longer
// help) the nearest one: a spare standby unit stays on standby for it (R9);
// otherwise the nearest Available unit is asked to replace the last one
// (R11, M18), or put on standby (M2, M7) if it never had one.
func (w *World) cover(kind Kind) {
	for _, inc := range w.incidents {
		if !inc.open() || !inc.needsStandby(kind) || w.hasStandby(inc, kind) || len(w.offersFor(inc.ID, OfStandby)) > 0 {
			continue
		}
		var spares, free []*Actor
		for _, u := range w.pick(kind, Standby) {
			if w.spare(u) && w.job(u.ID, inc.ID, RoleStandby) == nil {
				spares = append(spares, u)
			}
		}
		for _, u := range w.pick(kind, Available) {
			if !inc.declined[RoleStandby+"|"+u.ID] {
				free = append(free, u)
			}
		}
		// A spare standby unit stays on standby for the remaining incident
		// (R9) before a free one is alerted.
		units := ranked(spares, inc.Victim)
		if len(units) == 0 {
			units = ranked(free, inc.Victim)
		}
		if len(units) == 0 {
			continue
		}
		u := units[0]
		switch {
		case w.status(u) == Standby:
			w.addStandby(u, inc, "")
			msg := "M2"
			if kind == KindBoda {
				msg = "M7"
				w.m7(u, inc)
			} else {
				w.m2(u, inc, "")
			}
			w.event(inc, "standby", "R9", msg, u.ID, fmt.Sprintf("%s, already on standby nearby, now also stands by for this incident", u.Label))
		case inc.hadStandby[kind]:
			old := w.lastStandby(inc, kind)
			text := w.m7Text(inc)
			if kind == KindAmbulance {
				text = fmt.Sprintf("Standby: incident at %s. You are the nearest ambulance. A trained responder is being sent to assess. You will be alerted if needed.", inc.Place)
			}
			w.offer(u, inc, OfStandby, "M18", "Replacing "+old+": standby", "Replacing "+old+": "+text, acceptDecline, w.cfg.Params.ResponseTimeout.Duration,
				offerExtra{replaces: old, role: RoleStandby, stage: SgStandby})
		default:
			w.putOnStandby(u, inc, rule(kind))
		}
	}
}

func (w *World) hasStandby(inc *Incident, kind Kind) bool {
	for _, j := range w.jobsFor(inc.ID, RoleStandby) {
		if a := w.actor(j.Actor); a != nil && a.Kind == kind {
			return true
		}
	}
	return false
}

// lastStandby names the unit that last stood by for the incident.
func (w *World) lastStandby(inc *Incident, kind Kind) string {
	name := "the previous unit"
	for _, c := range inc.Contacts {
		if a := w.actor(c.Actor); a != nil && a.Kind == kind && c.Role == RoleStandby && (c.Answer == "sent" || c.Answer == "accepted") {
			name = a.Label
		}
	}
	return name
}

// retire releases an incident's standby units of a kind that are no longer
// needed (R8): first each can cover another incident that lost its own
// (R9); a unit left with no standby at all is sent the stand-down (M14).
func (w *World) retire(inc *Incident, kind Kind, except string) {
	w.cover(kind)
	for _, j := range w.jobsFor(inc.ID, RoleStandby) {
		u := w.actor(j.Actor)
		if u.Kind != kind || u.ID == except {
			continue
		}
		w.dropJob(j)
		if len(w.jobsOf(u.ID)) == 0 && len(w.offersOf(u.ID)) == 0 {
			w.m14(u, inc)
			w.event(inc, "stand-down", "R8", "M14", u.ID, u.Label+" stood down")
		} else {
			w.event(inc, "stand-down", "R9", "", u.ID, u.Label+" no longer stands by for this incident; it stays on standby for another")
		}
	}
}

// leaveStandby takes a unit off standby everywhere: it was dispatched, or
// is no longer available. The incidents it covered are covered again.
func (w *World) leaveStandby(u *Actor) {
	for _, j := range w.jobsOf(u.ID) {
		if j.Role == RoleStandby {
			w.dropJob(j)
		}
	}
	w.cover(u.Kind)
}

// ---------- The first responder (R2, R3, R13) ----------

// findResponder applies R2 to the nearest Available VHT and boda rider not
// yet asked, or waits for one: the search escalates after 10 minutes (R12).
func (w *World) findResponder(inc *Incident) {
	if inc.State != StFinding || inc.FR != "" || w.pendingFirst(inc) {
		return
	}
	if w.planShared(inc) {
		return
	}
	v := w.nearestFree(KindVHT, inc, RoleFirst)
	b := w.nearestFree(KindBoda, inc, RoleFirst)
	if v == nil && b == nil {
		if !inc.Times["waiting"].After(inc.search) {
			inc.Times["waiting"] = w.now
			w.event(inc, "search", "R3", "", "", "No community responder is Available to ask; still searching (an agent takes over after the search time, R12)")
		}
		return
	}
	dv, db := dist(v, inc), dist(b, inc)
	var a *Actor
	var mode, why string
	switch {
	case b != nil && (v == nil || db < dv):
		a, mode = b, "boda"
		why = fmt.Sprintf("%s (%s) is nearer than any VHT", b.Label, km(db))
	case dv <= w.cfg.Params.VHTRadiusM:
		a, mode = v, "walk"
		why = fmt.Sprintf("%s is within %s (%s) and nearer than any boda rider: walks", v.Label, km(w.cfg.Params.VHTRadiusM), km(dv))
	default:
		a, mode = v, "pickup"
		why = fmt.Sprintf("%s is nearest (%s) but farther than %s: a boda rider will bring them", v.Label, km(dv), km(w.cfg.Params.VHTRadiusM))
	}
	w.event(inc, "choose", "R2", "", a.ID, why)
	w.offer(a, inc, OfFirst, "M3", "Emergency: "+inc.Place, w.m3Text(a, inc), acceptDecline, w.cfg.Params.ResponseTimeout.Duration, offerExtra{mode: mode})
}

func dist(a *Actor, inc *Incident) float64 {
	if a == nil {
		return 0
	}
	return DistanceM(a.located(), inc.Victim)
}

// pendingFirst: someone is being asked to be the incident's first
// responder (M3, M18 or a shared trip's M19).
func (w *World) pendingFirst(inc *Incident) bool {
	for _, o := range w.offers {
		if (o.Incident == inc.ID && o.Kind == OfFirst) || (o.Kind == OfShared && o.partner == inc.ID) {
			return true
		}
	}
	return false
}

// nearestFree is the nearest Available actor of a kind not yet asked for
// this role of this incident (R1, R3).
func (w *World) nearestFree(kind Kind, inc *Incident, role string) *Actor {
	return w.nearestFreeTo(kind, inc, role, inc.Victim)
}

func (w *World) nearestFreeTo(kind Kind, inc *Incident, role string, p Point) *Actor {
	var free []*Actor
	for _, a := range w.pick(kind, Available) {
		if !inc.declined[role+"|"+a.ID] {
			free = append(free, a)
		}
	}
	if r := ranked(free, p); len(r) > 0 {
		return r[0]
	}
	return nil
}

// ---------- Offers (Notified) and the cascade (R3) ----------

type offerExtra struct {
	mode, replaces, role, stage, partner string
}

// offer asks one actor and starts its timeout. A feature phone gets a USSD
// push with an SMS fallback once the session lapses; a smartphone an alert.
func (w *World) offer(a *Actor, inc *Incident, kind, msg, title, text string, opts []Option, timeout time.Duration, x offerExtra) *Offer {
	w.offerSeq++
	o := &Offer{ID: w.offerSeq, Actor: a.ID, Incident: inc.ID, Kind: kind, Msg: msg, Title: title, Text: text, Options: opts,
		Sent: w.now, Deadline: w.now.Add(timeout), mode: x.mode, replaces: x.replaces, role: x.role, stage: x.stage, partner: x.partner}
	if a.Device == Feature {
		o.Push, o.pushEnds = true, w.now.Add(min(w.cfg.Params.USSDPushLifetime.Duration, timeout))
		w.deliver(Message{ID: msg, To: a.ID, Channel: "ussd", Text: text + " " + optionWords(opts), Incident: inc.ID})
	} else {
		w.deliver(Message{ID: msg, To: a.ID, Channel: "app", Title: title, Text: text, Incident: inc.ID})
	}
	w.offers = append(w.offers, o)
	role := kind
	if x.role != "" {
		role = x.role
	}
	w.contact(inc, a, msg, role, "waiting", o.ID)
	w.event(inc, "offer", ruleOf(kind), msg, a.ID, fmt.Sprintf("%s sent to %s (%s, %s away); answer within %s",
		msg, a.Label, deviceWords(a), km(DistanceM(a.located(), inc.Victim)), mins(timeout)))
	return o
}

func ruleOf(kind string) string {
	switch kind {
	case OfShared:
		return "R13"
	case OfDispatch:
		return "R6"
	case OfTransport:
		return "R7"
	case OfStandby:
		return "R11"
	}
	return "R1"
}

func deviceWords(a *Actor) string {
	if a.Kind == KindAmbulance {
		if a.Device == Smart {
			return "crew screen"
		}
		return "crew feature phone"
	}
	if a.Device == Smart {
		return "smartphone"
	}
	return "feature phone"
}

func optionWords(opts []Option) string {
	var s string
	for i, o := range opts {
		if i > 0 {
			s += " "
		}
		s += o.Key + " " + o.Label
	}
	return s
}

func mins(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d s", int(d.Seconds()))
	}
	if d%time.Minute == 0 {
		return fmt.Sprintf("%d min", int(d.Minutes()))
	}
	return fmt.Sprintf("%.1f min", d.Minutes())
}

func (w *World) contact(inc *Incident, a *Actor, msg, role, answer string, offer int) {
	inc.Contacts = append(inc.Contacts, Contact{Actor: a.ID, Label: a.Label, Msg: msg, Role: role, At: w.now, Answer: answer,
		DistM: DistanceM(a.located(), inc.Victim), offer: offer})
}

func (w *World) answered(inc *Incident, o *Offer, answer string) {
	for i := range inc.Contacts {
		if inc.Contacts[i].offer == o.ID {
			inc.Contacts[i].Answer, inc.Contacts[i].AnsAt = answer, w.now
		}
	}
}

// answer applies an actor's answer to an offer: "accept"/"ack" or
// "decline". A timeout answers "timeout".
func (w *World) answer(o *Offer, act string) error {
	inc := w.incident(o.Incident)
	a := w.actor(o.Actor)
	if inc == nil || a == nil {
		w.dropOffer(o)
		return refuse("That request has ended.")
	}
	w.dropOffer(o)
	yes := act == "accept" || act == "ack"
	switch {
	case yes && o.Kind == OfDispatch, yes && o.Kind == OfTransport:
		w.answered(inc, o, "acknowledged")
	case yes:
		w.answered(inc, o, "accepted")
	case act == "timeout":
		w.answered(inc, o, "no_answer")
	default:
		w.answered(inc, o, "declined")
	}
	if !yes {
		word := "declined"
		if act == "timeout" {
			word = "did not answer in time"
		}
		w.event(inc, "answer", "R3", o.Msg, a.ID, fmt.Sprintf("%s %s %s; not asked again for this incident", a.Label, word, o.Msg))
		w.declineOffer(o, inc, a)
		return nil
	}
	w.event(inc, "answer", "", o.Msg, a.ID, fmt.Sprintf("%s %s %s", a.Label, map[bool]string{true: "acknowledged", false: "accepted"}[o.Kind == OfDispatch || o.Kind == OfTransport], o.Msg))
	switch o.Kind {
	case OfFirst:
		w.acceptFirst(o, inc, a)
	case OfPickup:
		w.acceptPickup(o, inc, a)
	case OfShared:
		w.acceptShared(o, inc, a)
	case OfDispatch:
		w.acceptDispatch(o, inc, a)
	case OfTransport:
		w.acceptTransport(o, inc, a)
	case OfStandby:
		w.addStandby(a, inc, o.replaces)
		w.event(inc, "standby", "R11", "M18", a.ID, a.Label+" replaces "+o.replaces+" on standby")
	}
	return nil
}

// declineOffer moves a declined or lapsed request to the next nearest
// (R3); the actor is not offered this incident's role again.
func (w *World) declineOffer(o *Offer, inc *Incident, a *Actor) {
	role := o.Kind
	if o.Kind == OfShared {
		role = RolePickup
	}
	if o.Kind == OfStandby {
		role = RoleStandby
	}
	inc.declined[role+"|"+a.ID] = true
	switch o.Kind {
	case OfFirst:
		if inc.State == StFinding {
			w.findResponder(inc)
		} else {
			w.replaceFirst(inc, a.Kind, o.replaces)
		}
	case OfPickup:
		w.requestPickup(inc, o.replaces)
	case OfShared:
		i1 := w.incident(o.partner)
		inc.declined[RoleFirst+"|"+a.ID] = true // the shared trip was this incident's offer
		if i1 != nil {
			i1.declined[RolePickup+"|"+a.ID] = true
			if w.job(a.ID, i1.ID, RolePickup) == nil {
				w.requestPickup(i1, "")
			}
		}
		w.findResponder(inc)
	case OfDispatch:
		if j := w.job(a.ID, inc.ID, RoleStandby); j != nil {
			w.dropJob(j)
			if len(w.jobsOf(a.ID)) == 0 {
				w.m14(a, inc)
			}
		}
		if inc.State == StEscalated && inc.Ambulance == "" && o.replaces == "agent" {
			w.event(inc, "agent", "R12", "", a.ID, a.Label+" did not go: the agent chooses what next")
			return
		}
		w.dispatchAmbulance(inc, o.replaces)
	case OfTransport:
		if j := w.job(a.ID, inc.ID, RolePickup); j != nil {
			w.dropJob(j)
			w.m14(a, inc)
		}
		if j := w.job(a.ID, inc.ID, RoleStandby); j != nil {
			w.dropJob(j)
			if len(w.jobsOf(a.ID)) == 0 {
				w.m14(a, inc)
			}
		}
		w.requestTransport(inc, o.replaces)
	case OfStandby:
		w.cover(a.Kind)
	}
}

// ---------- Acceptance (Responder accepted, Assessing) ----------

func (w *World) acceptFirst(o *Offer, inc *Incident, a *Actor) {
	replacing := o.replaces
	inc.FR = a.ID
	w.withdrawFirst(inc)
	if replacing == "" {
		inc.State = StAccepted
		w.stamp(inc, "accepted")
		w.m5(inc, a)
		w.m6(inc)
	} else {
		w.m5(inc, a) // the caller had the previous responder's details (R11)
		w.event(inc, "replace", "R11", "M18", a.ID, a.Label+" replaces "+replacing+" as first responder")
	}
	j := &Job{Actor: a.ID, Incident: inc.ID, Role: RoleFirst, Since: w.now, replaced: replacing}
	w.jobs = append(w.jobs, j)
	if a.Kind == KindBoda {
		inc.Mode = "boda"
		j.Stage = SgGoing
		w.m4(a, inc)
	} else if DistanceM(a.located(), inc.Victim) <= w.cfg.Params.VHTRadiusM {
		if inc.Mode == "pickup" && inc.Pickup == "" {
			w.withdrawPickup(inc)
		}
		inc.Mode = "walk"
		j.Stage = SgWalking
		inc.needBoda = true
		w.m4(a, inc)
		if !w.hasStandby(inc, KindBoda) && inc.Assessment == "" {
			w.standbyNearest(inc, KindBoda)
		}
	} else {
		j.Stage = SgWaitPickup
		if inc.Mode == "walk" && inc.Assessment == "" {
			inc.needBoda = false
			w.retire(inc, KindBoda, "")
		}
		inc.Mode = "pickup"
		if p := w.actor(inc.Pickup); p != nil {
			if pj := w.job(p.ID, inc.ID, RolePickup); pj != nil {
				pj.vht, pj.Stage = a.ID, SgToVHT
				w.m9(inc, p)
				w.send(p, "M18", inc, fmt.Sprintf("Replacing %s: pick up VHT %s, %s from %s instead.", replacing, a.Label, a.Phone(), w.placeOf(a.Pos)),
					"Pick-up changed", fmt.Sprintf("Pick up VHT %s, %s from %s instead of %s.", a.Label, a.Phone(), w.placeOf(a.Pos), replacing), false)
			}
		} else {
			w.requestPickup(inc, "")
		}
	}
	if inc.State != StEscalated {
		inc.State = StAssessing
	}
	inc.recheck = w.now.Add(w.cfg.Params.StandbyExpiry.Duration)
}

// withdrawFirst ends any other first-responder request for the incident.
func (w *World) withdrawFirst(inc *Incident) {
	for _, o := range slices.Clone(w.offers) {
		if (o.Incident == inc.ID && o.Kind == OfFirst) || (o.Kind == OfShared && o.partner == inc.ID) {
			w.dropOffer(o)
			w.answered(inc, o, "withdrawn")
		}
	}
}

func (w *World) withdrawPickup(inc *Incident) {
	for _, o := range slices.Clone(w.offers) {
		if (o.Incident == inc.ID && o.Kind == OfPickup) || (o.Kind == OfShared && o.Incident == inc.ID) {
			w.dropOffer(o)
			w.answered(inc, o, "withdrawn")
		}
	}
}

// requestPickup asks the nearest Available boda rider to the VHT to bring
// them (M8, or M18 replacing a rider who could no longer help), unless a
// shared trip serves a nearby incident too (R13).
func (w *World) requestPickup(inc *Incident, replacing string) {
	if !inc.open() || inc.Pickup != "" || w.pendingPickup(inc) {
		return
	}
	v := w.actor(inc.FR)
	if v == nil || v.Kind != KindVHT || w.firstStage(inc) != SgWaitPickup {
		return // only a VHT still waiting is picked up: one already on scene is not
	}
	if replacing == "" && w.planSharedFromPickup(inc) {
		return
	}
	b := w.nearestFreeTo(KindBoda, inc, RolePickup, v.located())
	if b == nil {
		if !inc.Times["pickup_wait"].After(inc.search) {
			inc.Times["pickup_wait"] = w.now
			w.event(inc, "search", "R3", "", "", "No boda rider is Available to pick up "+v.Label+"; still searching")
		}
		return
	}
	msg, title, text := "M8", "Pick-up: VHT "+v.Label, w.m8Text(inc)
	if replacing != "" {
		msg, title, text = "M18", "Replacing "+replacing+": pick-up", "Replacing "+replacing+": "+text
	}
	w.offer(b, inc, OfPickup, msg, title, text, acceptDecline, w.cfg.Params.ResponseTimeout.Duration, offerExtra{replaces: replacing, role: RolePickup})
}

func (w *World) pendingPickup(inc *Incident) bool {
	for _, o := range w.offers {
		if (o.Incident == inc.ID && o.Kind == OfPickup) || (o.Kind == OfShared && o.partner == inc.ID) {
			return true
		}
	}
	return false
}

func (w *World) acceptPickup(o *Offer, inc *Incident, a *Actor) {
	inc.Pickup = a.ID
	w.jobs = append(w.jobs, &Job{Actor: a.ID, Incident: inc.ID, Role: RolePickup, Stage: SgToVHT, Since: w.now, vht: inc.FR, replaced: o.replaces})
	w.m9(inc, a)
	w.event(inc, "pickup", "", "M9", inc.FR, w.label(inc.FR)+" sent "+a.Label+"'s details")
	if v := w.actor(inc.FR); v != nil && v.carrier != "" {
		v.carrier = "" // the previous rider dropped them where they were
	}
}

// ---------- Shared trips (R13, S8): the mechanism approved on 2026-11-25 ----------
//
// Two open incidents are linked when they are within the shared-trip link
// radius. Responders are scarce for the second when no Available VHT or boda
// rider not yet asked is within the area radius of it. Then the boda rider
// bringing the first incident's VHT (asked with M8, or on the way to the
// VHT) is offered the shared trip instead (M19): collect the VHT, drop them
// at incident 1, then ride on to incident 2 as its first responder. If he
// declines, the trips stay apart: the pick-up goes on (or is asked of the
// next rider) and incident 2 cascades as usual.

// planShared looks for a shared trip that gives this incident its first
// responder.
func (w *World) planShared(i2 *Incident) bool {
	if !w.scarce(i2) {
		return false
	}
	for _, i1 := range w.incidents {
		if i1 == i2 || !i1.open() || i1.Mode != "pickup" || DistanceM(i1.At, i2.At) > w.cfg.Params.LinkRadiusM {
			continue
		}
		if vj := w.job(i1.FR, i1.ID, RoleFirst); vj == nil || vj.Stage != SgWaitPickup {
			continue
		}
		// The rider asked for the pick-up, or on the way to the VHT.
		var b *Actor
		var pending *Offer
		for _, o := range w.offers {
			if o.Incident == i1.ID && o.Kind == OfPickup && o.replaces == "" {
				b, pending = w.actor(o.Actor), o
			}
		}
		if b == nil {
			if pj := w.firstJob(i1, RolePickup); pj != nil && pj.Stage == SgToVHT && pj.partner == "" {
				b = w.actor(pj.Actor)
			}
		}
		if b == nil || i2.declined[RoleFirst+"|"+b.ID] || len(w.jobsOf(b.ID)) > 1 || (pending == nil && len(w.offersOf(b.ID)) > 0) {
			continue
		}
		if pending != nil {
			w.dropOffer(pending)
			w.answered(i1, pending, "withdrawn")
			w.event(i1, "shared", "R13", "M19", b.ID, "The pick-up request to "+b.Label+" becomes a shared trip with "+i2.Ref)
		}
		w.event(i2, "shared", "R13", "M19", b.ID, fmt.Sprintf("Responders are scarce within %s and %s (%s away) is open: %s is offered a shared trip",
			km(w.cfg.Params.AreaRadiusM), i1.Ref, km(DistanceM(i1.At, i2.At)), b.Label))
		w.offer(b, i2, OfShared, "M19", "Shared trip", w.m19Text(i1, i2), acceptDecline, w.cfg.Params.ResponseTimeout.Duration, offerExtra{partner: i1.ID, role: RoleFirst})
		return true
	}
	return false
}

// planSharedFromPickup: a VHT who needs a pick-up has accepted while a
// linked incident still has no first responder, and responders are scarce
// for it: the nearest rider is asked for the shared trip at once.
func (w *World) planSharedFromPickup(i1 *Incident) bool {
	v := w.actor(i1.FR)
	for _, i2 := range w.incidents {
		if i2 == i1 || i2.State != StFinding || i2.FR != "" || DistanceM(i1.At, i2.At) > w.cfg.Params.LinkRadiusM || !w.scarce(i2) ||
			len(w.offersFor(i2.ID, OfShared)) > 0 {
			continue
		}
		b := w.nearestFreeTo(KindBoda, i1, RolePickup, v.located())
		if b == nil || i2.declined[RoleFirst+"|"+b.ID] {
			continue
		}
		for _, o := range slices.Clone(w.offers) {
			if o.Incident == i2.ID && o.Kind == OfFirst {
				w.dropOffer(o)
				w.answered(i2, o, "withdrawn")
			}
		}
		w.event(i2, "shared", "R13", "M19", b.ID, fmt.Sprintf("Responders are scarce and %s needs a pick-up nearby: %s is offered a shared trip", i1.Ref, b.Label))
		w.offer(b, i2, OfShared, "M19", "Shared trip", w.m19Text(i1, i2), acceptDecline, w.cfg.Params.ResponseTimeout.Duration, offerExtra{partner: i1.ID, role: RoleFirst})
		return true
	}
	return false
}

// scarce: no Available community responder not yet asked is within the
// area radius of the incident.
func (w *World) scarce(inc *Incident) bool {
	for _, k := range []Kind{KindVHT, KindBoda} {
		if a := w.nearestFree(k, inc, RoleFirst); a != nil && DistanceM(a.located(), inc.Victim) <= w.cfg.Params.AreaRadiusM {
			return false
		}
	}
	return true
}

func (w *World) acceptShared(o *Offer, i2 *Incident, b *Actor) {
	i1 := w.incident(o.partner)
	if i1 == nil || !i1.open() {
		w.acceptFirst(o, i2, b) // the first incident closed meanwhile: an ordinary first response
		return
	}
	pj := w.firstJob(i1, RolePickup)
	if pj == nil || pj.Actor != b.ID {
		i1.Pickup = b.ID
		pj = &Job{Actor: b.ID, Incident: i1.ID, Role: RolePickup, Stage: SgToVHT, Since: w.now, vht: i1.FR}
		w.jobs = append(w.jobs, pj)
		w.m9(i1, b)
	}
	pj.partner = i2.ID
	i1.Linked, i2.Linked = i2.ID, i1.ID
	i2.FR, i2.Mode = b.ID, "shared"
	w.withdrawFirst(i2)
	w.jobs = append(w.jobs, &Job{Actor: b.ID, Incident: i2.ID, Role: RoleFirst, Stage: SgQueued, Since: w.now})
	w.stamp(i2, "accepted")
	w.m5(i2, b)
	w.m6(i2)
	i2.State = StAssessing
	i2.recheck = w.now.Add(w.cfg.Params.StandbyExpiry.Duration)
	w.event(i1, "shared", "R13", "", b.ID, fmt.Sprintf("%s takes %s to this incident, then rides on to %s", b.Label, w.label(i1.FR), i2.Ref))
}

func (w *World) firstJob(inc *Incident, role string) *Job {
	if j := w.jobsFor(inc.ID, role); len(j) > 0 {
		return j[0]
	}
	return nil
}

// ---------- The assessment (M10, R6, R7, R8) ----------

// assess records the first responder's assessment result.
func (w *World) assess(a *Actor, inc *Incident, result string) error {
	j := w.job(a.ID, inc.ID, RoleFirst)
	if inc.FR != a.ID || j == nil || j.Stage != SgOnScene || inc.Assessment != "" {
		return refuse("%s is not with the victim of %s to assess them.", a.Label, inc.Ref)
	}
	if !slices.Contains([]string{AssessAmbulance, AssessBoda, AssessSelf, AssessNone}, result) ||
		(result == AssessBoda && a.Kind != KindVHT) || (result == AssessSelf && a.Kind != KindBoda) {
		return refuse("not an assessment result")
	}
	inc.Assessment = result
	w.stamp(inc, "assessed")
	words := map[string]string{AssessAmbulance: "Ambulance needed: badly injured, cannot be moved on a boda", AssessBoda: "Boda transport: minor injury",
		AssessSelf: "I will transport the victim", AssessNone: "No transport needed"}[result]
	w.event(inc, "assessment", "R6", "M10", a.ID, a.Label+" assessed the victim: "+words)
	escalated := inc.State == StEscalated
	switch result {
	case AssessAmbulance:
		if !escalated {
			inc.State = StAmbulance
		}
		j.Stage = SgWithVictim
		w.releaseBodas(inc)
		w.dispatchAmbulance(inc, "")
	case AssessBoda:
		if !escalated {
			inc.State = StBodaTransfer
		}
		j.Stage = SgWithVictim
		w.retire(inc, KindAmbulance, "")
		w.requestTransport(inc, "")
	case AssessSelf:
		if !escalated {
			inc.State = StBodaTransfer
		}
		w.retire(inc, KindAmbulance, "")
		f := w.nearestFacility(inc.Victim)
		inc.Facility, inc.Transport = f.ID, a.ID
		j.Role, j.Stage, j.until, j.Since = RoleTransport, SgLoading, w.now.Add(w.cfg.Sim.BodaOnScene.Duration), w.now
		w.stamp(inc, "transport_acknowledged")
		w.m13(inc, a, true)
		w.event(inc, "transport", "R7", "M13", a.ID, a.Label+" stands the ambulance down and takes the victim to "+f.Name)
	case AssessNone:
		if !escalated {
			inc.State = StNoTransport
		}
		w.releaseBodas(inc)
		w.retire(inc, KindAmbulance, "")
		w.close(inc, "No transport needed: "+a.Label+" handled it on scene", false)
	}
	return nil
}

// releaseBodas stands down the standby rider (S1) and a pick-up rider
// waiting on scene (S3): the victim does not need them (R8).
func (w *World) releaseBodas(inc *Incident) {
	w.retire(inc, KindBoda, "")
	for _, j := range w.jobsFor(inc.ID, RolePickup) {
		if j.Stage == SgWaiting {
			w.dropJob(j)
			b := w.actor(j.Actor)
			w.m14(b, inc)
			w.event(inc, "stand-down", "R8", "M14", b.ID, b.Label+", waiting on scene, stood down")
		}
	}
}

// dispatchAmbulance sends M11 to the nearest standby ambulance of the
// incident, then the next nearest Available one (R3); with none left the
// incident goes to the agent at once (R12).
func (w *World) dispatchAmbulance(inc *Incident, replacing string) {
	if !inc.open() || inc.Ambulance != "" || len(w.offersFor(inc.ID, OfDispatch)) > 0 {
		return
	}
	var pool, free []*Actor
	for _, j := range w.jobsFor(inc.ID, RoleStandby) {
		if a := w.actor(j.Actor); a.Kind == KindAmbulance && a.OnDuty && !inc.declined[OfDispatch+"|"+a.ID] && len(w.offersOf(a.ID)) == 0 && w.status(a) == Standby {
			pool = append(pool, a)
		}
	}
	for _, a := range w.pick(KindAmbulance, Available) {
		if !inc.declined[OfDispatch+"|"+a.ID] {
			free = append(free, a)
		}
	}
	units := append(ranked(pool, inc.Victim), ranked(free, inc.Victim)...)
	if len(units) == 0 {
		w.escalate(inc, "The first responder confirmed an ambulance is needed and no ambulance is available")
		return
	}
	a := units[0]
	msg, title, text := "M11", "DISPATCH: "+inc.Place, w.m11Text(inc)
	if replacing != "" {
		msg, title, text = "M18", "Replacing "+replacing+": DISPATCH", "Replacing "+replacing+": "+text
	}
	w.stamp(inc, "dispatch_sent")
	w.offer(a, inc, OfDispatch, msg, title, text, acknowledge, w.cfg.Params.AckTimeout.Duration, offerExtra{replaces: replacing, role: RoleAmbulance})
}

func (w *World) acceptDispatch(o *Offer, inc *Incident, a *Actor) {
	inc.Ambulance = a.ID
	if j := w.job(a.ID, inc.ID, RoleStandby); j != nil {
		w.dropJob(j)
	}
	// The job first: covering the incidents it stood by for must not see
	// this ambulance as free.
	w.jobs = append(w.jobs, &Job{Actor: a.ID, Incident: inc.ID, Role: RoleAmbulance, Stage: SgMobilising, Since: w.now,
		until: w.now.Add(w.cfg.Sim.Mobilise.Duration), replaced: o.replaces})
	w.leaveStandby(a)
	w.retire(inc, KindAmbulance, "")
	inc.Facility = w.nearestFacility(inc.Victim).ID
	w.stamp(inc, "ambulance_acknowledged")
	if o.replaces != "" && o.replaces != "agent" {
		w.event(inc, "replace", "R11", "M18", a.ID, a.Label+" replaces "+o.replaces)
	}
	w.m13(inc, a, false)
}

// requestTransport asks for boda transport (M12): the rider who brought
// the VHT and waits on scene (S3), else the standby rider (S1), else the
// next nearest Available rider (R3, S8). With none, the agent takes over.
func (w *World) requestTransport(inc *Incident, replacing string) {
	if !inc.open() || inc.Transport != "" || len(w.offersFor(inc.ID, OfTransport)) > 0 {
		return
	}
	var first []*Actor
	for _, j := range w.jobsFor(inc.ID, RolePickup) {
		if a := w.actor(j.Actor); j.Stage == SgWaiting && !inc.declined[OfTransport+"|"+a.ID] {
			first = append(first, a)
		}
	}
	var pool, free []*Actor
	for _, j := range w.jobsFor(inc.ID, RoleStandby) {
		if a := w.actor(j.Actor); a.Kind == KindBoda && !inc.declined[OfTransport+"|"+a.ID] && len(w.offersOf(a.ID)) == 0 {
			pool = append(pool, a)
		}
	}
	for _, a := range w.pick(KindBoda, Available) {
		if !inc.declined[OfTransport+"|"+a.ID] {
			free = append(free, a)
		}
	}
	units := append(append(first, ranked(pool, inc.Victim)...), ranked(free, inc.Victim)...)
	if len(units) == 0 {
		w.escalate(inc, "Boda transport was requested and no boda rider is available")
		return
	}
	a := units[0]
	msg, title, text := "M12", "Transport needed: "+inc.Place, w.m12Text(inc)
	if replacing != "" {
		msg, title, text = "M18", "Replacing "+replacing+": transport", "Replacing "+replacing+": "+text
	}
	w.offer(a, inc, OfTransport, msg, title, text, acknowledge, w.cfg.Params.AckTimeout.Duration, offerExtra{replaces: replacing, role: RoleTransport})
}

func (w *World) acceptTransport(o *Offer, inc *Incident, a *Actor) {
	inc.Transport = a.ID
	stage := SgToVictim
	if j := w.job(a.ID, inc.ID, RolePickup); j != nil {
		w.dropJob(j) // the rider who brought the VHT is already on scene
	}
	inc.needBoda = false
	inc.Facility = w.nearestFacility(inc.Victim).ID
	w.jobs = append(w.jobs, &Job{Actor: a.ID, Incident: inc.ID, Role: RoleTransport, Stage: stage, Since: w.now, replaced: o.replaces})
	w.leaveStandby(a) // after the job: the rider is not free to cover anything
	w.retire(inc, KindBoda, "")
	w.stamp(inc, "transport_acknowledged")
	w.m13(inc, a, false)
}

// ---------- The transporting actor ----------

// pickedUp: an ambulance crew confirms they have taken over the victim.
func (w *World) pickedUp(a *Actor, inc *Incident) error {
	j := w.job(a.ID, inc.ID, RoleAmbulance)
	if j == nil || j.Stage != SgPickupReady {
		return refuse("%s is not on scene with the victim of %s.", a.Label, inc.Ref)
	}
	w.stamp(inc, "victim_picked_up")
	w.handover(inc, a)
	j.Stage, j.Since = SgTransporting, w.now
	f := w.facility(inc.Facility)
	w.event(inc, "pickup", "", "", a.ID, a.Label+" took over the victim; to "+f.Name)
	return nil
}

// handover releases the first responder once the transporting actor has
// the victim.
func (w *World) handover(inc *Incident, by *Actor) {
	inc.carriedBy = by.ID
	if j := w.job(inc.FR, inc.ID, RoleFirst); j != nil && inc.FR != by.ID {
		w.dropJob(j)
		w.event(inc, "handover", "", "", inc.FR, w.label(inc.FR)+" handed the victim over to "+by.Label+" and is Available again")
	}
	w.retire(inc, KindBoda, "")
	for _, pj := range w.jobsFor(inc.ID, RolePickup) {
		if pj.Actor != by.ID {
			w.dropJob(pj)
			w.m14(w.actor(pj.Actor), inc)
		}
	}
}

// delivered: the transporting actor confirms delivery (M15), which closes
// the incident.
func (w *World) delivered(a *Actor, inc *Incident) error {
	var j *Job
	for _, x := range w.jobsOf(a.ID) {
		if x.Incident == inc.ID && (x.Role == RoleTransport || x.Role == RoleAmbulance) {
			j = x
		}
	}
	if j == nil || j.Stage != SgAtFacility {
		return refuse("%s has not reached the facility with the victim of %s.", a.Label, inc.Ref)
	}
	f := w.facility(inc.Facility)
	w.stamp(inc, "delivered")
	w.event(inc, "delivered", "", "M15", a.ID, a.Label+" confirmed the victim delivered to "+f.Name)
	w.close(inc, "Victim delivered to "+f.Name, false)
	return nil
}

// ---------- Closing (Closed) ----------

// close ends an incident: every actor returns to Available, and the
// timeline is kept. byAgent: the agent closed it, so anyone still on it is
// stood down.
func (w *World) close(inc *Incident, why string, byAgent bool) {
	if !inc.open() {
		return
	}
	for _, o := range w.offersFor(inc.ID, "") {
		w.dropOffer(o)
		w.answered(inc, o, "withdrawn")
	}
	for _, o := range slices.Clone(w.offers) {
		if o.partner == inc.ID {
			w.dropOffer(o)
		}
	}
	inc.State = StClosed
	w.stamp(inc, "closed")
	for _, j := range w.jobsFor(inc.ID, "") {
		a := w.actor(j.Actor)
		w.dropJob(j)
		if j.Role == RoleStandby || byAgent {
			if len(w.jobsOf(a.ID)) == 0 {
				w.m14(a, inc)
				w.event(inc, "stand-down", "R8", "M14", a.ID, a.Label+" stood down")
			}
		}
	}
	if inc.carriedBy != "" {
		inc.carriedBy = ""
	}
	w.event(inc, "closed", "", "", "", "Closed: "+why)
	w.cover(KindAmbulance)
	w.cover(KindBoda)
}

// ---------- Escalation (R12) ----------

// escalate hands the incident to the 24/7 human agent with the full record
// (M16) and tells the caller and any first responder (M17). The platform
// stops asking; the standby units stay for the agent to use.
func (w *World) escalate(inc *Incident, reason string) {
	if !inc.open() || inc.Escalation != nil {
		return
	}
	for _, o := range slices.Clone(w.offers) {
		if (o.Incident == inc.ID && (o.Kind == OfFirst || o.Kind == OfPickup || o.Kind == OfShared)) || (o.Kind == OfShared && o.partner == inc.ID) {
			w.dropOffer(o)
			w.answered(inc, o, "withdrawn")
		}
	}
	inc.State = StEscalated
	inc.Escalation = &Escalation{At: w.now, Reason: reason, Calls: []string{}}
	w.stamp(inc, "escalated")
	w.event(inc, "escalated", "R12", "M16", w.agent().ID, "Escalated to the human agent: "+reason)
	w.m16(inc)
	w.m17(inc)
}

// ---------- R11: an actor who can no longer help ----------

// cantHelp releases an actor from everything they hold (M14) and puts the
// next nearest Available actor of the same role at the same stage (R11).
func (w *World) cantHelp(a *Actor) error {
	jobs, offers := w.jobsOf(a.ID), w.offersOf(a.ID)
	if len(jobs) == 0 && len(offers) == 0 {
		return refuse("%s has nothing to be released from.", a.Label)
	}
	for _, o := range offers {
		if err := w.answer(o, "decline"); err != nil {
			return err
		}
	}
	kinds := map[Kind]bool{}
	for _, j := range w.jobsOf(a.ID) {
		inc := w.incident(j.Incident)
		w.dropJob(j)
		if inc == nil || !inc.open() {
			continue
		}
		w.m14(a, inc)
		w.event(inc, "unavailable", "R11", "M14", a.ID, a.Label+" can no longer help ("+j.Role+", "+stageWords(j.Stage)+")")
		inc.declined[j.Role+"|"+a.ID] = true
		switch j.Role {
		case RoleStandby:
			kinds[a.Kind] = true
		case RoleFirst:
			if inc.carriedBy == a.ID {
				inc.carriedBy = ""
			}
			inc.FR = ""
			inc.search = w.now
			if j.Stage == SgQueued {
				// A shared trip's rider: incident 2 needs another first responder.
				inc.State = StFinding
				inc.Mode = ""
				w.findResponder(inc)
				continue
			}
			w.replaceFirst(inc, a.Kind, a.Label)
		case RolePickup:
			inc.Pickup = ""
			if v := w.actor(j.vht); v != nil && v.carrier == a.ID {
				v.carrier = ""
				if vj := w.job(v.ID, inc.ID, RoleFirst); vj != nil {
					vj.Stage = SgWaitPickup
				}
			}
			if j.Stage != SgWaiting {
				inc.search = w.now
				w.requestPickup(inc, a.Label)
			}
		case RoleTransport:
			inc.Transport = ""
			if inc.carriedBy == a.ID {
				inc.carriedBy = ""
			}
			w.requestTransport(inc, a.Label)
		case RoleAmbulance:
			inc.Ambulance = ""
			if inc.carriedBy == a.ID {
				inc.carriedBy = ""
			}
			w.dispatchAmbulance(inc, a.Label)
		}
	}
	for k := range kinds {
		w.cover(k)
	}
	return nil
}

// replaceFirst asks the next nearest Available actor of the same kind to
// take over a first responder's stage (M18).
func (w *World) replaceFirst(inc *Incident, kind Kind, replacing string) {
	if !inc.open() || inc.FR != "" || w.pendingFirst(inc) {
		return
	}
	a := w.nearestFree(kind, inc, RoleFirst)
	if a == nil {
		if !inc.Times["replace_wait"].After(inc.search) {
			inc.Times["replace_wait"] = w.now
			w.event(inc, "search", "R11", "", "", "No Available "+roleWords(kind)+" can replace "+replacing+" yet; still searching")
		}
		return
	}
	text := "Replacing " + replacing + ": " + w.m3Text(a, inc)
	if inc.Assessment == AssessAmbulance {
		text += " The victim needs the ambulance on its way: stay with them until handover."
	}
	w.offer(a, inc, OfFirst, "M18", "Replacing "+replacing, text, acceptDecline, w.cfg.Params.ResponseTimeout.Duration,
		offerExtra{replaces: replacing, role: RoleFirst})
}

// setDuty puts an actor on or off duty. Going off duty while holding a
// standby or a job is becoming unavailable (R11).
func (w *World) setDuty(a *Actor, on bool) error {
	if a.Kind == KindCaller || a.Kind == KindAgent {
		return refuse("only responders and crews go on or off duty")
	}
	if a.OnDuty == on {
		return nil
	}
	if !on && (len(w.jobsOf(a.ID)) > 0 || len(w.offersOf(a.ID)) > 0) {
		if err := w.cantHelp(a); err != nil {
			return err
		}
	}
	a.OnDuty = on
	if on {
		for _, inc := range w.incidents {
			if inc.open() {
				w.findResponder(inc)
			}
		}
		w.cover(a.Kind)
	}
	return nil
}

func stageWords(s string) string {
	return map[string]string{SgWalking: "walking to the victim", SgWaitPickup: "waiting for the pick-up", SgRiding: "riding to the victim",
		SgGoing: "riding to the victim", SgQueued: "on the shared trip", SgOnScene: "with the victim", SgWithVictim: "with the victim",
		SgToVHT: "on the way to the VHT", SgCarrying: "bringing the VHT", SgWaiting: "waiting on scene", SgStandby: "on standby",
		SgToVictim: "on the way to the victim", SgMobilising: "getting ready to leave", SgLoading: "helping the victim on",
		SgPickupReady: "on scene", SgTransporting: "taking the victim to the facility", SgAtFacility: "at the facility"}[s]
}
