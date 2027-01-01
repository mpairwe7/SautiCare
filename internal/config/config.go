// Package config loads Sauti's versioned behavioural configuration: the
// values field data may move (Guide §19) and the parameters the protocol
// freezes during the study window (Build Prompt rule 3.11). Deployment
// settings (DSNs, addresses) come from environment variables instead.
//
// Every file under gated/ is covered by the amendment gate and contributes to
// Fingerprint, the dispatch-parameter version stamped on every incident.
package config

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrNotProductionReady reports placeholder content that must never run live.
var ErrNotProductionReady = errors.New("config: not production ready")

// Duration unmarshals from strings like "90s" or "10m".
type Duration struct{ time.Duration }

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return fmt.Errorf("config: duration %q: %w", b, err)
	}
	d.Duration = v
	return nil
}

// Bundle is the complete loaded configuration.
type Bundle struct {
	ProtocolStatus  string
	ProtocolVersion string
	Study           Study
	Intake          Intake
	Dispatch        Dispatch
	Flags           Flags
	Screens         Screens
	Triage          Triage
	Tool1           Tool1
	SMS             SMS
	Responder       Responder
	Field           Field
	Tool2           Tool2
	Platform        Platform
	FrontDoor       FrontDoor
	// Fingerprint is "sha256:<hex>" over every gated file (path and content).
	Fingerprint string
}

// Study holds the study-window switch that freezes gated configuration.
type Study struct {
	WindowActive bool `yaml:"study_window_active"`
}

type protocolFile struct {
	ProtocolStatus  string `yaml:"protocol_status"`
	ProtocolVersion string `yaml:"protocol_version"`
}

// Intake holds Tool 1 session parameters.
type Intake struct {
	ResumeWindow           Duration       `yaml:"resume_window"`
	DispatchTriggerScreen  int            `yaml:"dispatch_trigger_screen"`
	DefaultScreenCharLimit int            `yaml:"default_screen_char_limit"`
	ScreenCharLimits       map[string]int `yaml:"screen_char_limits"`
	// FuzzyMatchMinSimilarity is the pg_trgm similarity a free-text landmark
	// needs to count as a match; below it the incident is located at ward
	// level and flagged for a location call-back (Build Prompt §12).
	FuzzyMatchMinSimilarity float64 `yaml:"fuzzy_match_min_similarity"`
	// AbandonAfter is how long an unfinished session may be silent before it
	// is flagged abandoned (and escalated after a danger yes, Guide §4).
	AbandonAfter Duration `yaml:"abandon_after"`
	// DedupWindow and DedupMaxZoneDistance merge calls about one emergency:
	// same category, zones at most this Chebyshev distance apart, first calls
	// within the window (Build Prompt §10.3).
	DedupWindow          Duration `yaml:"dedup_window"`
	DedupMaxZoneDistance int      `yaml:"dedup_max_zone_distance"`
}

// Dispatch holds Build Prompt §10.4 parameters.
type Dispatch struct {
	Mode               string       `yaml:"mode"`
	RingStepMetres     int          `yaml:"ring_step_metres"`
	RingInterval       Duration     `yaml:"ring_interval"`
	MaxRadiusMetres    int          `yaml:"max_radius_metres"`
	CascadeTimeout     Duration     `yaml:"cascade_timeout"`
	RedParallelCount   int          `yaml:"red_parallel_count"`
	ForwardAckTimeout  Duration     `yaml:"forward_ack_timeout"`
	VoiceFallbackAfter Duration     `yaml:"voice_fallback_after"`
	RedEscalationAfter Duration     `yaml:"red_escalation_after"`
	FollowUpAfter      Duration     `yaml:"follow_up_after"`
	StoppingRule       StoppingRule `yaml:"stopping_rule"`
	RankingOrder       []string     `yaml:"ranking_order"`
	RankingVersion     string       `yaml:"ranking_version"`
	Escalation         Escalation   `yaml:"escalation"`
}

// Escalation tiers the coordinator line (ADR-0029 rule 8): after
// BackupAfterCalls unanswered rings of one escalation, the backup endpoint
// rings as well.
type Escalation struct {
	BackupAfterCalls int `yaml:"backup_after_calls"`
}

// StoppingRule is the study's dispatch stopping rule (Guide §14): red
// dispatch failure above MaxFailureRate across Window consecutive red
// incidents suspends dispatch automatically (O6).
type StoppingRule struct {
	Window         int     `yaml:"window"`
	MaxFailureRate float64 `yaml:"max_failure_rate"`
}

// Triage holds the trust anchors for clinical rule bundles: who may sign
// them (ML-DSA-65 public keys, base64, by key ID) and which bundle runs.
// Changing either is a protocol change under the amendment gate.
type Triage struct {
	RulesFile   string            `yaml:"rules_file"`
	TrustedKeys map[string]string `yaml:"trusted_keys"`
	// ApprovedSHA256 is the lower-case hex sha256 of the one signed bundle
	// that may run (ADR-0043): the signature proves who signed it, the
	// digest which bundle is approved. Production refuses it empty.
	ApprovedSHA256 string `yaml:"approved_sha256"`
}

// Flags are the section 11 enhancements, all false during the study, and
// the protocol proposals of the UX audit, each false (today's protocol)
// until the PI amends the protocol through the amendment gate.
type Flags struct {
	AndroidApp   bool `yaml:"android_app"`
	CallerLink   bool `yaml:"caller_link"`
	SpeechAssist bool `yaml:"speech_assist"`
	AppAPI       bool `yaml:"app_api"`
	// OutOfAreaEscalateAfterDanger: "Somewhere else" after a danger yes or a
	// red classification flags and escalates the incident and leaves it
	// open, instead of closing it (F-07; ADR-0034).
	OutOfAreaEscalateAfterDanger bool `yaml:"out_of_area_escalate_after_danger"`
	// CapabilityAwareForwarding: prefer forwarding-enabled facilities with
	// matching MoH capabilities (CEmONC, NICU, Emergency Unit) before falling
	// back to nearest zone distance (ADR-0047).
	CapabilityAwareForwarding bool `yaml:"capability_aware_forwarding"`
	// EMSDeskNotify: ring the ward's 912 dispatch centre about each red
	// incident (ADR-0063, Option A).
	EMSDeskNotify bool `yaml:"ems_desk_notify"`
	// EMSAmbulanceRequest: the responder on scene can ask for an ambulance on
	// the USSD menu (ADR-0063). 912 decides.
	EMSAmbulanceRequest bool `yaml:"ems_ambulance_request"`
	// RedToCoordinator: a red report rings the coordinator line as soon as the
	// place is known, and a red caller on the voice line is put through at once
	// (ADR-0073).
	RedToCoordinator bool `yaml:"red_to_coordinator"`
	// SilentToCoordinator: a caller who never presses a key is put through to a
	// coordinator, instead of being cut off (ADR-0073).
	SilentToCoordinator bool `yaml:"silent_to_coordinator"`
	// EMSPhonedCases: a coordinator can enter a case that 912 phones in
	// (ADR-0073).
	EMSPhonedCases bool `yaml:"ems_phoned_cases"`
}

// On returns the YAML names of gated flags that are on. Production refuses
// every one of them until a later record lifts that refuse (ADR-0078).
func (f Flags) On() []string {
	var on []string
	for _, flag := range []struct {
		name string
		on   bool
	}{
		{"android_app", f.AndroidApp},
		{"caller_link", f.CallerLink},
		{"speech_assist", f.SpeechAssist},
		{"app_api", f.AppAPI},
		{"out_of_area_escalate_after_danger", f.OutOfAreaEscalateAfterDanger},
		{"capability_aware_forwarding", f.CapabilityAwareForwarding},
		{"ems_desk_notify", f.EMSDeskNotify},
		{"ems_ambulance_request", f.EMSAmbulanceRequest},
		{"red_to_coordinator", f.RedToCoordinator},
		{"silent_to_coordinator", f.SilentToCoordinator},
		{"ems_phoned_cases", f.EMSPhonedCases},
	} {
		if flag.on {
			on = append(on, flag.name)
		}
	}
	if on == nil {
		return []string{}
	}
	return on
}

// StartGates is what a dashboard may show about production start. It holds
// no secret and no caller data (ADR-0079).
type StartGates struct {
	ProtocolStatus  string   `json:"protocol_status"`
	ProductionReady bool     `json:"production_ready"`
	GatedFlagsOn    []string `json:"gated_flags_on"`
	SpeechAssist    bool     `json:"speech_assist"`
}

// StartGates reports the committed start gates of this bundle.
func (b Bundle) StartGates() StartGates {
	return StartGates{
		ProtocolStatus:  b.ProtocolStatus,
		ProductionReady: b.ProductionReady() == nil,
		GatedFlagsOn:    b.Flags.On(),
		SpeechAssist:    b.Flags.SpeechAssist,
	}
}

// Laboratory reports whether this process is still a laboratory deployment.
func Laboratory(environment string, g StartGates) bool {
	return environment != "production" || !g.ProductionReady
}

// AnalyticsNote is the laboratory stamp that production analytics carry.
// It holds no secret and no caller data (ADR-0080).
func (g StartGates) AnalyticsNote(environment string) string {
	env := environment
	if env == "" {
		env = "unset"
	}
	flags := "none"
	if len(g.GatedFlagsOn) > 0 {
		flags = strings.Join(g.GatedFlagsOn, ", ")
	}
	lab, ready, speech := "yes", "no", "off"
	if !Laboratory(environment, g) {
		lab = "no"
	}
	if g.ProductionReady {
		ready = "yes"
	}
	if g.SpeechAssist {
		speech = "on"
	}
	protocol := g.ProtocolStatus
	if protocol == "" {
		protocol = "unknown"
	}
	return fmt.Sprintf("Laboratory analytics. Environment %s. Laboratory: %s. Protocol %s. Production ready: %s. Gated flags on: %s. Speech assist: %s. This is not a production evaluation.",
		env, lab, protocol, ready, flags, speech)
}

// StampDisclaimer appends the laboratory analytics note to an observed-only disclaimer.
func StampDisclaimer(base, environment string, g StartGates) string {
	note := g.AnalyticsNote(environment)
	base = strings.TrimSpace(base)
	if base == "" {
		return note
	}
	return base + " " + note
}

// Screens holds adapter-level caller copy, keyed by language ("en", "lg").
// InternalError is the END screen given when a request cannot be processed:
// it names the free voice line (fail safe to a human, rule 3.14).
type Screens struct {
	InternalError map[string]string `yaml:"internal_error"`
}

// All returns every catalogue entry as name/lang/text triples.
func (s Screens) All() [][3]string {
	var out [][3]string
	for lang, text := range s.InternalError {
		out = append(out, [3]string{"internal_error", lang, text})
	}
	return out
}

// Platform holds ungated operational tuning.
type Platform struct {
	CheckpointInterval Duration `yaml:"checkpoint_interval"`
	OutboxBatchSize    int      `yaml:"outbox_batch_size"`
	RelayPollInterval  Duration `yaml:"relay_poll_interval"`
}

// Validate refuses values that no relay can run with. A missing key is zero,
// and a zero interval panics only when the relay starts to lead: every standby
// would look healthy, and each would die on taking over (F-21). Only the relay
// asks: a wrong value here must not keep the others from taking a call.
func (p Platform) Validate() error {
	if d := p.CheckpointInterval.Duration; d < time.Minute || d > time.Hour {
		return fmt.Errorf("config: platform.yaml: checkpoint_interval: %v is not between 1m and 1h", d)
	}
	if n := p.OutboxBatchSize; n < 1 || n > 10000 {
		return fmt.Errorf("config: platform.yaml: outbox_batch_size: %d is not between 1 and 10000", n)
	}
	if d := p.RelayPollInterval.Duration; d <= 0 || d > time.Minute {
		return fmt.Errorf("config: platform.yaml: relay_poll_interval: %v is not above 0 and at most 1m", d)
	}
	return nil
}

// placeholderMarkers appear in copy that has not been signed off.
// PENDING-MD-PI marks copy awaiting the Medical Director's and PI's sign-off
// (O6: the message callers get while dispatch is suspended).
var placeholderMarkers = []string{"PENDING-TRANSLATION", "PENDING-TOOL1", "PENDING-TOOL2", "PENDING-FIELD", "PENDING-MD-PI", "PENDING-SMS", "PENDING-RESPONDER", "XXX"}

// SuspensionReady reports whether dispatch may be suspended in production
// (O6): the message callers get while it is suspended must be approved by
// the Medical Director and the PI — no placeholder marker in any language.
func (b Bundle) SuspensionReady() error {
	var problems []string
	for _, lang := range b.Tool1.Languages {
		text := b.Tool1.Messages.DispatchSuspended[lang]
		if strings.TrimSpace(text) == "" {
			problems = append(problems, "messages.dispatch_suspended/"+lang+" is missing")
		}
		for _, m := range placeholderMarkers {
			if strings.Contains(text, m) {
				problems = append(problems, fmt.Sprintf("messages.dispatch_suspended/%s contains placeholder %q", lang, m))
			}
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("%w: %s", ErrNotProductionReady, strings.Join(problems, "; "))
	}
	return nil
}

// ProductionReady reports whether the bundle may run with SAUTI_ENV=production:
// the protocol content must be approved, no placeholder copy may remain, and
// every gated flag must stay off (ADR-0078).
func (b Bundle) ProductionReady() error {
	var problems []string
	if b.ProtocolStatus != "approved" {
		problems = append(problems, "protocol_status is "+b.ProtocolStatus)
	}
	// The adapter falls back to English; without it a failed request would
	// get an empty END screen and no voice line.
	if strings.TrimSpace(b.Screens.InternalError["en"]) == "" {
		problems = append(problems, "screen internal_error/en is missing")
	}
	if b.Tool1.Status != "approved" {
		problems = append(problems, "tool1 status is "+b.Tool1.Status)
	}
	if b.SMS.Status != "approved" {
		problems = append(problems, "sms status is "+b.SMS.Status)
	}
	if b.Responder.Status != "approved" {
		problems = append(problems, "responder status is "+b.Responder.Status)
	}
	if b.Field.Status != "approved" {
		problems = append(problems, "field status is "+b.Field.Status)
	}
	if b.Tool2.Status != "approved" {
		problems = append(problems, "tool2 status is "+b.Tool2.Status)
	}
	// The coordinator, the bridge and the texts use the number, whether or not a
	// text names it today.
	texts := append([][3]string{{"front-door", "free_number", b.FrontDoor.FreeNumber}}, b.Screens.All()...)
	texts = append(texts, b.Tool1.Texts()...)
	texts = append(texts, b.SMS.texts()...)
	texts = append(texts, b.Responder.texts()...)
	texts = append(texts, b.Tool2.texts()...)
	for _, e := range texts {
		for _, m := range placeholderMarkers {
			if strings.Contains(e[2], m) {
				problems = append(problems, fmt.Sprintf("screen %s/%s contains placeholder %q", e[0], e[1], m))
			}
		}
	}
	for _, name := range b.Flags.On() {
		problems = append(problems, "gated flag "+name+" is on")
	}
	if len(problems) > 0 {
		return fmt.Errorf("%w: %s", ErrNotProductionReady, strings.Join(problems, "; "))
	}
	return nil
}
