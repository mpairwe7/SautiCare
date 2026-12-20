package dispatch

import (
	"time"
	"uuid"

	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/responder"
)

// IssueParams alerts one responder (op.issue_alert). LogicVersion is the
// dispatch parameter version stamped on the alert and its event.
type IssueParams struct {
	IncidentID, ResponderID uuid.UUID
	Role                    responder.Role
	Ring, Wave              int
	LogicVersion            string
}

// Issued is the stored alert; Duplicate when the responder was already
// alerted for this incident (nobody is alerted twice).
type Issued struct {
	AlertID   uuid.UUID
	SentAt    time.Time
	Duplicate bool
}

// AcceptResult is what a responder hears after accepting.
type AcceptResult string

const (
	Accepted        AcceptResult = "accepted"
	AlreadyTaken    AcceptResult = "already_taken"    // "already taken, thank you"
	AlreadyAssigned AcceptResult = "already_assigned" // the responder is on another incident
	NoLongerNeeded  AcceptResult = "closed"           // the incident is closed, merged or past dispatch
	Ineligible      AcceptResult = "ineligible"       // responder certification expired before acceptance
)

// AcceptOutcome is the result of op.accept_alert.
type AcceptOutcome struct {
	Result     AcceptResult
	IncidentID uuid.UUID
	Role       responder.Role
}

// Delivery attempt purposes and channels (op.alert_attempts).
const (
	PurposeAlert     = "alert"
	PurposeStandDown = "stand_down"

	ChannelUSSDPush = "ussd_push"
	ChannelSMS      = "sms"
	ChannelVoice    = "voice"
	ChannelUSSDPull = "ussd_pull"
)

// Due is an incident whose dispatch wake has come, leased to this worker.
// Gen is the timer generation at the claim: a newer fact keeps it due.
type Due struct {
	IncidentID uuid.UUID
	Gen        int64
}

// Snapshot is one incident's dispatch facts as stored, before the worker
// adds the pool, facilities, suspension and parameters to make a State.
type Snapshot struct {
	IncidentID      uuid.UUID
	State           incident.State
	Severity        incident.Severity
	Category        string
	AgeBand         string
	DispatchedAt    *time.Time
	RedSince        *time.Time     // when the incident became red, if it is
	Zone            *incident.Zone // for a ward-level location, the ward's centre
	LocationQuality string         // landmark, fuzzy or ward (incident.Quality*)
	Ward            string
	Alerts          []Alert
	Assigned        map[responder.Role]uuid.UUID
	AcceptedAt      *time.Time // the first open acceptance
	Forwards        []ForwardState
	Escalations     []string
	CallerNotified  []string
}

// HeldAlert is a pending alert on an incident still looking for help. Its
// responder holds it and may hold no other (one alert per responder, 0042):
// where its incident is decides whether a new incident is nearer to them.
type HeldAlert struct {
	AlertID, ResponderID, IncidentID uuid.UUID
	Severity                         incident.Severity
	Zone                             *incident.Zone
	LocationQuality                  string
	Ward                             string
}

// ControlEntry is one row of the dispatch control log: the dated register
// of suspensions, resumptions and stopping-rule breaches (O6).
type ControlEntry struct {
	At       time.Time
	Action   string // suspended, resumed, stopping_rule_breached
	Reason   string
	StaffID  *uuid.UUID // nil: automatic (the stopping rule)
	Failures int        // stopping_rule_breached only
	Window   int
}

// Reminder is an availability period about to end (review focus 4: the
// expiry reminder is sent once per period).
type Reminder struct {
	ResponderID uuid.UUID
	Until       time.Time
}

// Notice is a caller notice to deliver (a recorded caller.notified).
type Notice struct {
	AttemptID, IncidentID uuid.UUID
	Kind                  string
	Channel               string
}

// MessageFacts are the coded facts a message may show about an incident
// (hard constraint 6: never a name, a clinical answer or a number).
type MessageFacts struct {
	Reference incident.Reference
	Severity  incident.Severity
	Category  string // Tool 1 category code
	Ward      string // gazetteer ward ID
	Landmark  string // gazetteer landmark ID ("other": a free-text landmark, never sent)
	Language  string // the caller's Tool 1 language
}

// ResponderAlert is a responder's own recent alert, as their menu shows it.
type ResponderAlert struct {
	AlertID, IncidentID uuid.UUID
	Role                responder.Role
	Outcome             string
	Facts               MessageFacts
	Assigned            bool // the responder holds the incident's open assignment
	// Actionable: the alert lapsed (no_response) while its incident still
	// looks for help and its role is open, so an acceptance still counts
	// (op.accept_alert since 0015; the menu offers it since 0041, F-26).
	Actionable bool
}

// AlertHistory is one line of a responder's history (scenario 10).
type AlertHistory struct {
	AlertID, IncidentID uuid.UUID
	Role                responder.Role
	SentAt              time.Time
	Outcome             string
	DeclineReason       string
	RespondedAt         *time.Time
}

// VoiceAlert is an alert due a voice call (the ladder: SMS at once, voice
// when still pending after voice_fallback_after).
type VoiceAlert struct {
	AlertID, ResponderID uuid.UUID
}

// ForwardCall is a forwarded facility to call (press 1 to acknowledge).
type ForwardCall struct {
	IncidentID uuid.UUID
	FacilityID string
}

// CoordinatorCall is an incident to ring the coordinator line about: every
// distinct reason of its escalations not yet acknowledged (Roles[i] is the
// role of Reasons[i]'s newest escalation, or ""), Seq the newest of them,
// which an acknowledgement covers; Calls counts the rings since the last
// acknowledgement.
type CoordinatorCall struct {
	IncidentID uuid.UUID
	Seq        int64
	Reasons    []string
	Roles      []string
	Reference  incident.Reference
	Calls      int
	Severity   string // "" before classification
}

// BridgeTarget is an open assignment the masked bridge can connect: the
// incident, its number (for "the last 4 digits"), and the assigned role and
// responder (Build Prompt §10.5).
type BridgeTarget struct {
	IncidentID  uuid.UUID
	Reference   incident.Reference
	Role        responder.Role
	ResponderID uuid.UUID
}

// Who began a bridge call, and how it ended (op.bridge_calls).
const (
	BridgeByVHT         = "vht"
	BridgeByTransporter = "transporter"
	BridgeByCaller      = "caller"

	BridgeConnected = "connected"
	BridgeNoAnswer  = "no_answer"
	BridgeFailed    = "failed"
)

// Surge is more emergencies than responders (Build Prompt §10.4): the
// incidents waiting for a first acceptance against the responders free now.
// Incidents queue by severity, then T2; nothing is dropped.
type Surge struct {
	Waiting, Available int
	Surge              bool
}
