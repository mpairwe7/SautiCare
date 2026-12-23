package assist

import (
	"context"
	"strings"
	"time"
)

// DefaultSpeechTimeout is the speech-assist deadline. It is independent of
// the IVR ARI operation budget (3 s).
const DefaultSpeechTimeout = 8 * time.Second

// OutcomeKind is what the voice line should do next.
type OutcomeKind int

const (
	// OutcomeKeypad means fall back to the keypad landmark menu. ASR
	// down, busy, timeout, unmatched transcript, two failures, or the
	// flag being off all take this path. The existing coordinator
	// fail-safe still applies if the keypad path itself cannot serve.
	OutcomeKeypad OutcomeKind = iota
	// OutcomeReadBack means play the matched landmark and ask for a
	// keypad confirmation. Nothing is dispatched yet.
	OutcomeReadBack
	// OutcomeConfirmed means the caller pressed 1. LandmarkID is a
	// gazetteer ID in the caller's ward, never free text.
	OutcomeConfirmed
	// OutcomeRetry means one landmark attempt failed; the caller may
	// speak again. A second failure becomes OutcomeKeypad.
	OutcomeRetry
)

// Outcome is the result of one speech-assist step. It never carries a
// severity or a dispatch decision.
type Outcome struct {
	Kind       OutcomeKind
	LandmarkID string
	ReadBack   string
	Disclosure string
	Failures   int
	Keypad     bool
}

// Session is one call's optional landmark assist. The keypad remains
// available at every step.
type Session struct {
	Enabled bool
	// DevSynthetic lets development and testing drive this session with
	// synthetic WAVE files while speech_assist stays false (ADR-0053).
	// Live caller audio is still refused. Production wiring never sets it.
	DevSynthetic  bool
	Transcriber   Transcriber
	Matcher       Matcher
	SpeechTimeout time.Duration
	failures      int
	pending       Place
}

func (s *Session) active() bool {
	return s != nil && (s.Enabled || s.DevSynthetic)
}

// Disclosure is the gated listening notice. It is empty while speech
// assist is off, so the live keypad line never plays it. A DEV synthetic
// session does not play this notice: it is not the live voice line.
func (s *Session) Disclosure(language string) string {
	if s == nil || !s.Enabled {
		return ""
	}
	if strings.EqualFold(language, "lg") {
		return "Sauti ekozesa enkola ey'otoma okuwulira erinnya ly'ekifo kyokka. Nyiga ennamba ku keypad bw'oba oyagala."
	}
	return "An automated system is listening for a landmark name only. You can use the keypad at any time."
}

// Failures is the unmatched or rejected landmark count.
func (s *Session) Failures() int {
	if s == nil {
		return 0
	}
	return s.failures
}

// OfferLandmark transcribes in-memory audio, matches only inside wardID,
// and returns a read-back or a keypad fallback. Audio is discarded before
// return. Live audio is refused while the ethics gate is closed.
func (s *Session) OfferLandmark(ctx context.Context, audio []byte, language, wardID string, src Source) Outcome {
	defer Discard(audio)
	if s == nil || !s.active() {
		return Outcome{Kind: OutcomeKeypad, Keypad: true}
	}
	if s.DevSynthetic && !s.Enabled && src != SourceSynthetic {
		return Outcome{Kind: OutcomeKeypad, Keypad: true, Failures: s.failures}
	}
	if err := AllowCapture(src, s.Enabled, EthicsAmendment); err != nil {
		return Outcome{Kind: OutcomeKeypad, Keypad: true, Failures: s.failures}
	}
	if err := CheckLanguage(language); err != nil {
		return s.fail()
	}
	if strings.TrimSpace(wardID) == "" || s.Transcriber == nil || s.Matcher == nil {
		return Outcome{Kind: OutcomeKeypad, Keypad: true, Failures: s.failures}
	}
	timeout := s.SpeechTimeout
	if timeout <= 0 {
		timeout = DefaultSpeechTimeout
	}
	sctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tr, err := s.Transcriber.Transcribe(sctx, audio, language)
	if err != nil || !tr.LandmarkOnly {
		// ASR down, busy, timeout, or a non-landmark result: keypad now.
		return Outcome{Kind: OutcomeKeypad, Keypad: true, Failures: s.failures}
	}
	place := s.Matcher.Match(wardID, tr.Text)
	if !place.Found || place.LandmarkID == "" {
		return s.fail()
	}
	s.pending = place
	return Outcome{
		Kind:       OutcomeReadBack,
		LandmarkID: place.LandmarkID,
		ReadBack:   place.Name,
		Disclosure: s.Disclosure(language),
		Failures:   s.failures,
	}
}

// Confirm applies the keypad answer to a read-back. "1" accepts the
// gazetteer landmark. Any other key is a failure; two failures fall back
// to the keypad menu. Confirm never decides severity.
func (s *Session) Confirm(digit string) Outcome {
	if s == nil || !s.active() {
		return Outcome{Kind: OutcomeKeypad, Keypad: true}
	}
	if s.pending.Found && strings.TrimSpace(digit) == "1" {
		id := s.pending.LandmarkID
		s.pending = Place{}
		return Outcome{Kind: OutcomeConfirmed, LandmarkID: id, Failures: s.failures}
	}
	s.pending = Place{}
	return s.fail()
}

func (s *Session) fail() Outcome {
	s.failures++
	s.pending = Place{}
	if s.failures >= MaxFailures {
		return Outcome{Kind: OutcomeKeypad, Keypad: true, Failures: s.failures}
	}
	return Outcome{Kind: OutcomeRetry, Failures: s.failures}
}

// UseKeypad reports whether the keypad landmark menu must run. After
// MaxFailures this is always true.
func (o Outcome) UseKeypad() bool {
	return o.Kind == OutcomeKeypad || o.Keypad || o.Failures >= MaxFailures
}
