package ems

import (
	"fmt"
	"strings"
)

// The message catalogue (design: Message catalogue). Each message has a
// feature-phone version (an SMS, or a USSD prompt with an SMS fallback) and
// a smartphone version (an app notification: a title and a body). The
// wording is the design's, filled in by the platform; SMS stay short.

// Incident types a caller can report, in menu order.
var Types = []struct{ ID, Label string }{
	{"injury", "Injury or accident"},
	{"illness", "Sudden illness"},
	{"maternal", "Pregnancy or birth"},
	{"other", "Other emergency"},
}

func typeLabel(id string) string {
	for _, t := range Types {
		if t.ID == id {
			return t.Label
		}
	}
	return "Emergency"
}

func (inc *Incident) typeWords() string { return strings.ToLower(typeLabel(inc.Type)) }

// role words for M5 and M13.
func roleWords(k Kind) string {
	switch k {
	case KindVHT:
		return "VHT"
	case KindBoda:
		return "boda rider"
	case KindAmbulance:
		return "ambulance"
	}
	return string(k)
}

// send delivers one catalogue message to an actor on their phone's channel:
// an SMS on a feature phone, an app notification on a smartphone (with an
// SMS copy when backup is set), the screen for the agent.
func (w *World) send(a *Actor, id string, inc *Incident, sms, title, app string, backup bool) {
	if a == nil {
		return
	}
	incID := ""
	if inc != nil {
		incID = inc.ID
	}
	switch {
	case a.Kind == KindAgent:
		w.deliver(Message{ID: id, To: a.ID, Channel: "screen", Title: title, Text: app, Incident: incID})
	case a.Device == Smart:
		w.deliver(Message{ID: id, To: a.ID, Channel: "app", Title: title, Text: app, Incident: incID})
		if backup {
			w.deliver(Message{ID: id, To: a.ID, Channel: "sms", Text: sms, Incident: incID})
		}
	default:
		w.deliver(Message{ID: id, To: a.ID, Channel: "sms", Text: sms, Incident: incID})
	}
}

func (w *World) deliver(m Message) {
	w.seq++
	m.Seq, m.At = w.seq, w.now
	w.msgs = append(w.msgs, m)
	if len(w.msgs) > maxMessages {
		w.msgs = w.msgs[len(w.msgs)-maxMessages:]
	}
	ref := ""
	if inc := w.incident(m.Incident); inc != nil {
		ref = inc.Ref
	}
	to := m.To
	if a := w.actor(m.To); a != nil {
		to = a.Label
	}
	text := m.Text
	if m.Title != "" && m.Channel != "sms" {
		text = m.Title + ": " + m.Text
	}
	w.addFeed(FeedItem{At: m.At, Kind: "message", Incident: m.Incident, Ref: ref, Msg: m.ID, Channel: m.Channel, To: to, Text: text})
}

func (w *World) addFeed(f FeedItem) {
	w.feed = append(w.feed, f)
	if len(w.feed) > maxFeed {
		w.feed = w.feed[len(w.feed)-maxFeed:]
	}
}

// event adds a line to an incident's timeline and the activity feed.
func (w *World) event(inc *Incident, kind, rule, msg, actor, text string) {
	inc.Timeline = append(inc.Timeline, Event{At: w.now, Kind: kind, Rule: rule, Msg: msg, Actor: actor, Text: text})
	w.addFeed(FeedItem{At: w.now, Kind: "event", Incident: inc.ID, Ref: inc.Ref, Msg: msg, Rule: rule, Text: text})
}

func (w *World) stamp(inc *Incident, key string) {
	if _, ok := inc.Times[key]; !ok {
		inc.Times[key] = w.now
	}
}

func (w *World) label(id string) string {
	if a := w.actor(id); a != nil {
		return a.Label
	}
	return id
}

func (w *World) callerPhone(inc *Incident) string {
	if c := w.actor(inc.Caller); c != nil {
		return c.Phone()
	}
	return "[number]"
}

// ---------- The messages ----------

func (w *World) m1(inc *Incident) {
	t := "Your emergency has been received. Sauti Care is finding the nearest trained responder."
	w.send(w.actor(inc.Caller), "M1", inc, t, "Emergency received", t, false)
}

func (w *World) m2(a *Actor, inc *Incident, replacing string) {
	t := fmt.Sprintf("Standby: incident at %s. You are the nearest ambulance. A trained responder is being sent to assess. You will be alerted if needed.", inc.Place)
	w.send(a, "M2", inc, t, "Standby: "+inc.Place, t, false)
}

func (w *World) m3Text(a *Actor, inc *Incident) string {
	return fmt.Sprintf("Emergency: %s at %s, about %s from you. You are the nearest trained responder.",
		inc.typeWords(), inc.Place, km(DistanceM(a.located(), inc.Victim)))
}

func (w *World) m4(a *Actor, inc *Incident) {
	t := fmt.Sprintf("Incident details: %s, caller phone %s, type %s.", inc.Place, w.callerPhone(inc), inc.typeWords())
	w.send(a, "M4", inc, t, "Incident details", t, true)
}

func (w *World) m5(inc *Incident, fr *Actor) {
	t := fmt.Sprintf("%s, a trained %s, is on the way. Phone: %s.", fr.Label, roleWords(fr.Kind), fr.Phone())
	w.send(w.actor(inc.Caller), "M5", inc, t, fr.Label+" is on the way", t, false)
}

func (w *World) m6(inc *Incident) {
	t := fmt.Sprintf("Update: a first responder has accepted and is heading to the incident at %s to assess whether you are needed.", inc.Place)
	for _, j := range w.jobsFor(inc.ID, RoleStandby) {
		if a := w.actor(j.Actor); a != nil && a.Kind == KindAmbulance {
			w.send(a, "M6", inc, t, "Update: responder heading to "+inc.Place, t, false)
			w.event(inc, "update", "R5", "M6", a.ID, a.Label+" told a first responder is heading to assess")
		}
	}
}

func (w *World) m7Text(inc *Incident) string {
	return fmt.Sprintf("You are the nearest boda rider to an incident at %s. VHT %s is on the way. Stay on standby; you will be alerted if needed.",
		inc.Place, w.label(inc.FR))
}

func (w *World) m7(a *Actor, inc *Incident) {
	t := w.m7Text(inc)
	w.send(a, "M7", inc, t, "Standby: "+inc.Place, t, false)
}

func (w *World) m8Text(inc *Incident) string {
	v := w.actor(inc.FR)
	return fmt.Sprintf("Pick-up: take VHT %s, %s from %s to an incident at %s.", v.Label, v.Phone(), w.placeOf(v.Pos), inc.Place)
}

func (w *World) m9(inc *Incident, boda *Actor) {
	t := fmt.Sprintf("Boda rider %s, %s is coming to pick you up and take you to the incident. Incident: %s, caller %s, %s.",
		boda.Label, boda.Phone(), inc.Place, w.callerPhone(inc), inc.typeWords())
	w.send(w.actor(inc.FR), "M9", inc, t, boda.Label+" is coming for you", t, true)
}

func (w *World) m11Text(inc *Incident) string {
	who := "none yet"
	if fr := w.actor(inc.FR); fr != nil {
		who = fr.Label + ", " + fr.Phone()
	}
	return fmt.Sprintf("DISPATCH: go now to %s. %s. Responder on scene: %s. Caller: %s.", inc.Place, typeLabel(inc.Type), who, w.callerPhone(inc))
}

func (w *World) m12Text(inc *Incident) string {
	fr := w.actor(inc.FR)
	return fmt.Sprintf("Transport needed at %s: %s, %s is with the victim, who can travel by boda.", inc.Place, fr.Label, fr.Phone())
}

// m13 tells the first responder and the caller who is coming, or that the
// victim is on the way to a facility.
func (w *World) m13(inc *Incident, by *Actor, taking bool) {
	var t string
	if taking {
		t = fmt.Sprintf("Update: the victim is being taken to a health facility by %s. Contact: %s.", by.Label, by.Phone())
	} else {
		t = fmt.Sprintf("Update: %s (%s) is on the way. Contact: %s.", by.Label, roleWords(by.Kind), by.Phone())
	}
	title := by.Label + " is on the way"
	if taking {
		title = "Victim on the way to a facility"
	}
	if fr := w.actor(inc.FR); fr != nil && fr.ID != by.ID {
		w.send(fr, "M13", inc, t, title, t, false)
	}
	w.send(w.actor(inc.Caller), "M13", inc, t, title, t, false)
}

func (w *World) m14(a *Actor, inc *Incident) {
	t := fmt.Sprintf("Stand-down: the incident at %s no longer needs you. You are released. Thank you.", inc.Place)
	w.send(a, "M14", inc, t, "Stand-down", t, false)
}

func (w *World) m16(inc *Incident) {
	var asked []string
	for _, c := range inc.Contacts {
		asked = append(asked, fmt.Sprintf("%s %s %s", c.Label, c.Msg, c.Answer))
	}
	var standby []string
	for _, j := range w.jobsFor(inc.ID, RoleStandby) {
		standby = append(standby, w.label(j.Actor))
	}
	t := fmt.Sprintf("Escalated %s: %s at %s. Caller %s. Reason: %s. Contacted: %s. Standby units: %s.",
		inc.Ref, typeLabel(inc.Type), inc.Place, w.callerPhone(inc), inc.Escalation.Reason,
		orNone(strings.Join(asked, "; ")), orNone(strings.Join(standby, ", ")))
	w.send(w.agent(), "M16", inc, t, "Escalated "+inc.Ref, t, false)
}

func (w *World) m17(inc *Incident) {
	t := "A Sauti emergency agent is now handling this case personally and is arranging help."
	w.send(w.actor(inc.Caller), "M17", inc, t, "An agent is handling your case", t, false)
	if fr := w.actor(inc.FR); fr != nil {
		w.send(fr, "M17", inc, t, "An agent is handling this case", t, false)
	}
}

func (w *World) m19Text(i1, i2 *Incident) string {
	v := w.actor(i1.FR)
	return fmt.Sprintf("Shared trip: pick up VHT %s at %s, drop them at incident 1 (%s), then go to incident 2 (%s) as first responder.",
		v.Label, w.placeOf(v.Pos), i1.Place, i2.Place)
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// placeOf names a point by its nearest landmark and ward.
func (w *World) placeOf(p Point) string {
	l := w.nearestLandmark(p)
	if ward := w.geo.wardName(l.Ward); ward != "" {
		return "near " + l.Name + ", " + ward
	}
	return "near " + l.Name
}

// Reply options of the prompts.
var (
	acceptDecline = []Option{{Key: "1", Label: "Accept", act: "accept"}, {Key: "2", Label: "Decline", act: "decline"}}
	acknowledge   = []Option{{Key: "1", Label: "Acknowledge", act: "ack"}, {Key: "2", Label: "I cannot go", act: "decline"}}
)
