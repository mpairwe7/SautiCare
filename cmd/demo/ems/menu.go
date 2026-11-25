package ems

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Code is the Sauti USSD code of the ambulance dispatch option: a caller
// dials it to report, everyone else to get the menu of their stage (R10).
const Code = "*384*5#"

// Menu is what an actor's stage offers (R10): the text of their USSD
// screen, and the app's buttons. Every channel acts through it.
type Menu struct {
	Title    string   `json:"title"`
	Text     string   `json:"text"`
	Options  []Option `json:"options"`
	Incident string   `json:"incident,omitempty"`
	Offer    int      `json:"offer,omitempty"`
	Stage    string   `json:"stage,omitempty"`
}

// OptionView is an option as the page sees it: its act code included.
type OptionView struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Act   string `json:"act"`
}

var cantHelpOption = Option{Key: "9", Label: "I can no longer help", act: "canthelp"}

// menu builds an actor's stage-aware menu.
func (w *World) menu(a *Actor) Menu {
	if a.Kind == KindCaller {
		return w.callerMenu(a)
	}
	if a.Kind == KindAgent {
		return Menu{Title: "Agent on duty", Text: "Escalated incidents appear on the agent screen."}
	}
	jobs := w.jobsOf(a.ID)
	if offers := w.offersOf(a.ID); len(offers) > 0 {
		o := offers[0]
		m := Menu{Title: o.Title, Text: o.Text, Incident: o.Incident, Offer: o.ID}
		for _, op := range o.Options {
			m.Options = append(m.Options, Option{Key: op.Key, Label: op.Label, act: fmt.Sprintf("%s:%d", op.act, o.ID)})
		}
		if len(jobs) > 0 {
			m.Options = append(m.Options, cantHelpOption)
		}
		return m
	}
	slices.SortStableFunc(jobs, func(x, y *Job) int { return rank(x) - rank(y) })
	if len(jobs) > 0 {
		return w.jobMenu(a, jobs)
	}
	if !a.OnDuty {
		return Menu{Title: "Off duty", Text: "Sauti Care: you are off duty and will not be alerted.", Options: []Option{{Key: "1", Label: "Go on duty", act: "on"}}}
	}
	opts := []Option{{Key: "1", Label: "Go off duty", act: "off"}}
	if a.Device == Feature {
		opts = append(opts, Option{Key: "2", Label: "Check in my location", act: "checkin"})
	}
	return Menu{Title: "Available", Text: "Sauti Care: you are Available. You will be alerted when you are the nearest.", Options: opts}
}

// rank orders a menu's jobs: the one moving them first, standby last.
func rank(j *Job) int {
	switch {
	case j.Role == RoleStandby:
		return 9
	case j.Role == RolePickup:
		return 0
	case j.Stage == SgQueued:
		return 5
	}
	return 1
}

func (w *World) jobMenu(a *Actor, jobs []*Job) Menu {
	j := jobs[0]
	inc := w.incident(j.Incident)
	m := Menu{Incident: inc.ID, Stage: j.Stage, Options: []Option{cantHelpOption}}
	caller := w.callerPhone(inc)
	togo := func(p Point) string { return km(DistanceM(a.Pos, p)) + " to go" }
	switch j.Role {
	case RoleStandby:
		var places []string
		for _, x := range jobs {
			if x.Role == RoleStandby {
				places = append(places, w.incident(x.Incident).Place)
			}
		}
		m.Title = "Standby"
		m.Text = fmt.Sprintf("Standby: incident at %s. Ready, not moving: you will be alerted if needed.", strings.Join(places, "; "))
	case RoleFirst:
		switch j.Stage {
		case SgWalking, SgGoing:
			m.Title = "Going to the victim"
			m.Text = fmt.Sprintf("Going to %s: %s. Caller %s. %s.", inc.Place, inc.typeWords(), caller, togo(inc.Victim))
		case SgWaitPickup:
			m.Title = "Waiting for the pick-up"
			if p := w.actor(inc.Pickup); p != nil {
				m.Text = fmt.Sprintf("%s, %s is coming to pick you up for %s (%s away).", p.Label, p.Phone(), inc.Place, km(DistanceM(p.Pos, a.Pos)))
			} else {
				m.Text = "Sauti is finding a boda rider to bring you to " + inc.Place + "."
			}
		case SgRiding:
			m.Title = "On the way"
			m.Text = fmt.Sprintf("Riding with %s to %s. %s.", w.label(a.carrier), inc.Place, togo(inc.Victim))
		case SgQueued:
			m.Title = "Shared trip"
			m.Text = "After the drop-off, go to " + inc.Place + " as first responder."
		case SgOnScene:
			m.Title = "Assess the victim"
			m.Text = "With the victim at " + inc.Place + ". Assessment result:"
			if a.Kind == KindVHT {
				m.Options = []Option{{Key: "1", Label: "Ambulance needed (cannot be moved on a boda)", act: "assess:ambulance:" + inc.ID},
					{Key: "2", Label: "Boda transport (minor injury)", act: "assess:boda:" + inc.ID},
					{Key: "3", Label: "No transport needed", act: "assess:none:" + inc.ID}, cantHelpOption}
			} else {
				m.Options = []Option{{Key: "1", Label: "Ambulance needed", act: "assess:ambulance:" + inc.ID},
					{Key: "2", Label: "I will transport the victim", act: "assess:self:" + inc.ID},
					{Key: "3", Label: "No transport needed", act: "assess:none:" + inc.ID}, cantHelpOption}
			}
		case SgWithVictim:
			m.Title = "Stay with the victim"
			m.Text = "Stay with the victim until the handover. " + w.whoComes(inc)
		}
	case RolePickup:
		v := w.actor(j.vht)
		vl := "the VHT"
		if v != nil {
			vl = v.Label
		}
		switch j.Stage {
		case SgToVHT:
			m.Title = "Pick-up"
			m.Text = fmt.Sprintf("Pick up VHT %s at %s (%s), then take them to %s.", vl, w.placeOf(v.Pos), togo(v.Pos), inc.Place)
			if i2 := w.incident(j.partner); i2 != nil {
				m.Title = "Shared trip"
				m.Text += " Then ride on to " + i2.Place + " as first responder."
			}
		case SgCarrying:
			m.Title = "Bringing the VHT"
			m.Text = fmt.Sprintf("Taking VHT %s to %s. %s.", vl, inc.Place, togo(inc.Victim))
		case SgWaiting:
			m.Title = "Wait on scene"
			m.Text = fmt.Sprintf("Wait at %s: VHT %s is assessing. You may be asked to transport the victim.", inc.Place, vl)
		}
	case RoleTransport:
		f := w.facility(inc.Facility)
		switch j.Stage {
		case SgToVictim:
			m.Title = "Transport"
			m.Text = fmt.Sprintf("Go to the victim at %s (%s), then to %s.", inc.Place, togo(inc.Victim), f.Name)
		case SgLoading:
			m.Title = "Helping the victim on"
			m.Text = "Helping the victim onto the boda. Then to " + f.Name + "."
		case SgTransporting:
			m.Title = "Taking the victim"
			m.Text = fmt.Sprintf("Taking the victim to %s. %s.", f.Name, togo(f.Point))
		case SgAtFacility:
			m.Title = "Confirm the delivery"
			m.Text = "At " + f.Name + "."
			m.Options = []Option{{Key: "1", Label: "Victim delivered to " + f.Name, act: "delivered:" + inc.ID}}
		}
	case RoleAmbulance:
		f := w.facility(inc.Facility)
		switch j.Stage {
		case SgMobilising:
			m.Title = "Dispatched"
			m.Text = fmt.Sprintf("Dispatch acknowledged: leave now for %s (%s).", inc.Place, km(DistanceM(a.Pos, inc.Victim)))
		case SgToVictim:
			m.Title = "On the way"
			m.Text = fmt.Sprintf("On the way to %s: %s, about %s. Responder: %s.", inc.Place, togo(inc.Victim), mins(w.eta(a, inc.Victim)), w.frWords(inc))
		case SgPickupReady:
			m.Title = "On scene"
			m.Text = "On scene at " + inc.Place + ". Take over the victim from " + w.frWords(inc) + "."
			m.Options = []Option{{Key: "1", Label: "Victim picked up", act: "picked:" + inc.ID}, cantHelpOption}
		case SgTransporting:
			m.Title = "Taking the victim"
			m.Text = fmt.Sprintf("Taking the victim to %s. %s.", f.Name, togo(f.Point))
		case SgAtFacility:
			m.Title = "Confirm the delivery"
			m.Text = "At " + f.Name + "."
			m.Options = []Option{{Key: "1", Label: "Victim delivered to " + f.Name, act: "delivered:" + inc.ID}}
		}
	}
	return m
}

func (w *World) frWords(inc *Incident) string {
	if fr := w.actor(inc.FR); fr != nil {
		return fr.Label + ", " + fr.Phone()
	}
	return "none on scene"
}

// whoComes says who is on the way to the victim, for the first responder
// and the caller.
func (w *World) whoComes(inc *Incident) string {
	switch {
	case inc.Escalation != nil && inc.Ambulance == "" && inc.Transport == "":
		return "A Sauti emergency agent is arranging help."
	case inc.Ambulance != "":
		a := w.actor(inc.Ambulance)
		return fmt.Sprintf("%s is on the way (%s, about %s). Contact %s.", a.Label, km(DistanceM(a.Pos, inc.Victim)), mins(w.eta(a, inc.Victim)), a.Phone())
	case inc.Transport != "":
		a := w.actor(inc.Transport)
		return fmt.Sprintf("%s is on the way (%s). Contact %s.", a.Label, km(DistanceM(a.Pos, inc.Victim)), a.Phone())
	case len(w.offersFor(inc.ID, OfDispatch)) > 0:
		return "Sauti is dispatching the standby ambulance."
	case len(w.offersFor(inc.ID, OfTransport)) > 0:
		return "Sauti is alerting the boda rider."
	}
	return "Sauti is arranging transport."
}

func (w *World) callerMenu(a *Actor) Menu {
	for i := len(w.incidents) - 1; i >= 0; i-- {
		inc := w.incidents[i]
		if inc.Caller != a.ID || !inc.open() {
			continue
		}
		last := "Your emergency has been received."
		for _, m := range w.msgs {
			if m.To == a.ID && m.Incident == inc.ID {
				last = m.Text
			}
		}
		return Menu{Title: "Your emergency " + inc.Ref, Text: last, Incident: inc.ID}
	}
	return Menu{Title: "Sauti Care", Text: "Report an emergency.", Options: []Option{{Key: "1", Label: "Report an emergency", act: "report"}}}
}

// act carries out an option's act code for an actor.
func (w *World) act(a *Actor, code string) (string, error) {
	parts := strings.Split(code, ":")
	inc := func(i int) (*Incident, error) {
		if len(parts) <= i {
			return nil, refuse("no incident given")
		}
		x := w.incident(parts[i])
		if x == nil || !x.open() {
			return nil, refuse("That incident is no longer open.")
		}
		return x, nil
	}
	switch parts[0] {
	case "accept", "decline", "ack":
		if len(parts) != 2 {
			return "", refuse("no request given")
		}
		id, _ := strconv.Atoi(parts[1])
		for _, o := range w.offers {
			if o.ID == id && o.Actor == a.ID {
				msg, kind := o.Msg, o.Kind
				if err := w.answer(o, parts[0]); err != nil {
					return "", err
				}
				if parts[0] == "decline" {
					return "Declined. Sauti asks the next nearest.", nil
				}
				if kind == OfDispatch || kind == OfTransport {
					return msg + " acknowledged. Go now.", nil
				}
				return msg + " accepted. Thank you.", nil
			}
		}
		return "", refuse("That request has ended: it was answered, withdrawn or timed out.")
	case "assess":
		if len(parts) != 3 {
			return "", refuse("no result given")
		}
		x, err := inc(2)
		if err != nil {
			return "", err
		}
		if err := w.assess(a, x, parts[1]); err != nil {
			return "", err
		}
		return "Assessment recorded. " + w.whoComes(x), nil
	case "picked":
		x, err := inc(1)
		if err != nil {
			return "", err
		}
		if err := w.pickedUp(a, x); err != nil {
			return "", err
		}
		return "Pick-up confirmed. To " + w.facility(x.Facility).Name + ".", nil
	case "delivered":
		x, err := inc(1)
		if err != nil {
			return "", err
		}
		f := w.facility(x.Facility).Name
		if err := w.delivered(a, x); err != nil {
			return "", err
		}
		return "Delivery to " + f + " confirmed. Incident closed. Thank you.", nil
	case "canthelp":
		if err := w.cantHelp(a); err != nil {
			return "", err
		}
		return "You are released. Sauti asks the next nearest to take over.", nil
	case "off":
		if err := w.setDuty(a, false); err != nil {
			return "", err
		}
		return "You are off duty.", nil
	case "on":
		if err := w.setDuty(a, true); err != nil {
			return "", err
		}
		return "You are on duty and Available.", nil
	}
	return "", refuse("unknown action")
}

// ---------- USSD ----------

type session struct {
	actor  string
	screen string
	opts   []Option
	text   string
	typ    string
	ward   string
	used   time.Time // wall
}

const maxSessions, sessionAge = 200, 3 * time.Minute

// USSD answers one request of a USSD session on Code: dialling (no
// session), or the next input. A token "push:<offer>" answers a
// network-initiated prompt (M3, M8, M11, M12, M18, M19).
func (w *World) USSD(wall time.Time, actorID, token, input string) (string, string, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick(wall)
	for k, s := range w.sessions {
		if wall.Sub(s.used) > sessionAge {
			delete(w.sessions, k)
		}
	}
	if id, ok := strings.CutPrefix(token, "push:"); ok {
		return w.pushReply(actorID, id, input)
	}
	if token == "" {
		a := w.actor(actorID)
		if a == nil || a.Kind == KindAgent {
			return "", "", false, refuse("unknown phone")
		}
		if len(w.sessions) >= maxSessions {
			return "", "", false, refuse("The demo is busy; try again in a minute.")
		}
		s := &session{actor: a.ID, used: wall}
		tok := newToken()
		w.sessions[tok] = s
		text, end := w.ussdRoot(a, s)
		if end {
			delete(w.sessions, tok)
			tok = ""
		}
		return tok, text, end, nil
	}
	s := w.sessions[token]
	if s == nil || s.actor != actorID {
		return "", "Session ended.", true, nil
	}
	s.used = wall
	text, end := w.ussdStep(w.actor(s.actor), s, strings.TrimSpace(input))
	if end {
		delete(w.sessions, token)
		token = ""
	}
	return token, text, end, nil
}

func newToken() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (w *World) pushReply(actorID, id, input string) (string, string, bool, error) {
	n, _ := strconv.Atoi(id)
	for _, o := range w.offers {
		if o.ID != n || o.Actor != actorID {
			continue
		}
		if !o.Push {
			return "", "USSD session ended. Dial " + Code + " or reply to the SMS.", true, nil
		}
		for _, op := range o.Options {
			if op.Key == strings.TrimSpace(input) {
				text, err := w.act(w.actor(actorID), fmt.Sprintf("%s:%d", op.act, o.ID))
				if err != nil {
					return "", errText(err), true, nil
				}
				return "", text, true, nil
			}
		}
		return "push:" + id, "Choose from the list.\n" + o.Text + "\n" + optionLines(o.Options), false, nil
	}
	return "", "That request has ended.", true, nil
}

func errText(err error) string {
	var r *ErrRefused
	if errors.As(err, &r) {
		return r.Msg
	}
	return "Something went wrong. Try again."
}

func optionLines(opts []Option) string {
	var lines []string
	for _, o := range opts {
		lines = append(lines, o.Key+" "+o.Label)
	}
	return strings.Join(lines, "\n")
}

func (w *World) show(s *session, screen, prompt string, opts []Option) (string, bool) {
	s.screen, s.opts = screen, opts
	s.text = prompt
	if len(opts) > 0 {
		s.text += "\n" + optionLines(opts)
	}
	return s.text, false
}

func (w *World) ussdRoot(a *Actor, s *session) (string, bool) {
	m := w.menu(a)
	if a.Kind == KindCaller && len(m.Options) > 0 {
		var opts []Option
		for i, t := range Types {
			opts = append(opts, Option{Key: strconv.Itoa(i + 1), Label: t.Label, act: t.ID})
		}
		return w.show(s, "type", "Sauti Care emergency. What happened?", opts)
	}
	if len(m.Options) == 0 {
		return "Sauti Care: " + m.Text, true
	}
	return w.show(s, "menu", "Sauti Care: "+m.Title+"\n"+m.Text, m.Options)
}

func (w *World) ussdStep(a *Actor, s *session, in string) (string, bool) {
	var choice *Option
	for i := range s.opts {
		if s.opts[i].Key == in {
			choice = &s.opts[i]
		}
	}
	if choice == nil {
		return "Choose from the list.\n" + s.text, false
	}
	switch s.screen {
	case "type":
		s.typ = choice.act
		return w.wardScreen(s, "Which ward are you in?")
	case "ward", "cward":
		s.ward = choice.act
		next := "place"
		if s.screen == "cward" {
			next = "cplace"
		}
		return w.show(s, next, "Nearest place to you?", w.landmarkOptions(s.ward))
	case "place":
		l, _ := w.geo.landmark(choice.act)
		place := l.Name + ", " + w.geo.wardName(l.Ward)
		inc, err := w.report(a, s.typ, l.Point, place, "ussd")
		if err != nil {
			return errText(err), true
		}
		return "Your emergency has been received (" + inc.Ref + "). Sauti Care is finding the nearest trained responder.", true
	case "cplace":
		l, _ := w.geo.landmark(choice.act)
		a.CheckIn, a.Pos = l.Point, l.Point
		return "Checked in near " + l.Name + ", " + w.geo.wardName(l.Ward) + ". Sauti uses this place to find the nearest.", true
	case "menu":
		if choice.act == "checkin" {
			return w.wardScreen(s, "Check in: which ward are you in?")
		}
		text, err := w.act(a, choice.act)
		if err != nil {
			return errText(err), true
		}
		return text, true
	}
	return "Session ended.", true
}

func (w *World) wardScreen(s *session, prompt string) (string, bool) {
	var opts []Option
	for i, wd := range w.geo.Wards {
		opts = append(opts, Option{Key: strconv.Itoa(i + 1), Label: wd.Name, act: wd.ID})
	}
	screen := "ward"
	if strings.HasPrefix(prompt, "Check in") {
		screen = "cward"
	}
	return w.show(s, screen, prompt, opts)
}

func (w *World) landmarkOptions(ward string) []Option {
	var opts []Option
	for _, l := range w.geo.Landmarks {
		if l.Ward == ward {
			opts = append(opts, Option{Key: strconv.Itoa(len(opts) + 1), Label: l.Name, act: l.ID})
		}
	}
	return opts
}

// ---------- SMS replies ----------

// SMS takes a reply an actor sent by SMS: the number of an option of their
// current menu, as the SMS fallback of every prompt asks.
func (w *World) SMS(wall time.Time, actorID, text string) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.tick(wall)
	a := w.actor(actorID)
	if a == nil || a.Kind == KindAgent || a.Kind == KindCaller {
		return "", refuse("Only responders and crews reply to Sauti by SMS in this demo.")
	}
	key := strings.TrimSpace(text)
	w.deliver(Message{To: a.ID, Channel: "sms-out", Text: key})
	m := w.menu(a)
	for _, o := range m.Options {
		if o.Key == key && o.act != "checkin" {
			reply, err := w.act(a, o.act)
			if err != nil {
				reply = errText(err)
			}
			w.deliver(Message{To: a.ID, Channel: "sms", Text: "Sauti: " + reply, Incident: m.Incident})
			return reply, nil
		}
	}
	reply := "Sauti: that reply matches nothing to answer now. Dial " + Code + " for your menu."
	w.deliver(Message{To: a.ID, Channel: "sms", Text: reply})
	return reply, nil
}
