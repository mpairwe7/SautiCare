// Package assist is the optional speech-assist port (P2). It never decides
// severity or dispatch, never stores caller audio, and stays inert while
// speech_assist is false. The keypad Tool 1 path remains required
// (ADR-0023, ADR-0052, ADR-0053). This package must not import
// internal/triage or internal/location.
package assist

import (
	"context"
	"errors"
	"strings"
)

// ErrDisabled reports that speech_assist is off, so transcription is refused
// without contacting any ASR sidecar.
var ErrDisabled = errors.New("assist: speech_assist is off")

// ErrNotLandmark reports that speech assist was asked to capture something
// other than a spoken landmark.
var ErrNotLandmark = errors.New("assist: speech assist may capture a landmark only")

// ErrLanguage reports a missing or automatic language. The caller's IVR
// language is required; Whisper auto-detect is refused.
var ErrLanguage = errors.New("assist: language must be en or lg; auto-detect is refused")

// ErrLiveCapture reports that live caller audio was offered while the
// ethics gate is closed or speech_assist is false.
var ErrLiveCapture = errors.New("assist: live caller capture is blocked")

// EthicsAmendment is false until the PI records an ethics amendment and a
// DPIA update. Live caller capture stays blocked even if a local copy of
// flags.yaml turns speech_assist on.
const EthicsAmendment = false

// MaxFailures is how many unmatched or rejected landmark attempts fall
// back to the keypad menu (AIR-004).
const MaxFailures = 2

// AllowedLanguages are the IVR caller languages. Auto-detect is not among them.
var AllowedLanguages = []string{"en", "lg"}

// Transcript is a landmark-only ASR result. Callers must read it back and
// confirm on the keypad; two failures fall back to the keypad menu.
type Transcript struct {
	Text         string
	Language     string
	LandmarkOnly bool
}

// Transcriber turns in-memory audio into a landmark transcript. Audio is
// processed in memory and discarded; implementations must not persist it.
type Transcriber interface {
	Transcribe(ctx context.Context, audio []byte, language string) (Transcript, error)
}

// Place is a gazetteer hit inside one ward. Found is false when the
// transcript does not match a landmark in that ward.
type Place struct {
	LandmarkID string
	Name       string
	Found      bool
}

// Matcher resolves a transcript only inside the caller's ward. It must
// never return a free-text landmark for dispatch.
type Matcher interface {
	Match(wardID, transcript string) Place
}

// Gate wraps a Transcriber and refuses every call while speech_assist is
// false, without invoking the inner adapter.
type Gate struct {
	Enabled bool
	Inner   Transcriber
}

// Transcribe implements Transcriber.
func (g Gate) Transcribe(ctx context.Context, audio []byte, language string) (Transcript, error) {
	if !g.Enabled {
		return Transcript{}, ErrDisabled
	}
	if g.Inner == nil {
		return Transcript{}, ErrDisabled
	}
	if err := CheckLanguage(language); err != nil {
		return Transcript{}, err
	}
	tr, err := g.Inner.Transcribe(ctx, audio, language)
	if err != nil {
		return Transcript{}, err
	}
	tr.LandmarkOnly = true
	tr.Language = language
	return tr, nil
}

// Disabled is the inert adapter used whenever speech_assist is false.
func Disabled() Gate {
	return Gate{Enabled: false}
}

// CheckLanguage refuses empty, auto, and any language other than en or lg.
func CheckLanguage(language string) error {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "en", "lg":
		return nil
	default:
		return ErrLanguage
	}
}

// Discard zeros audio in memory after transcription (AIR-004).
func Discard(audio []byte) {
	clear(audio)
}
