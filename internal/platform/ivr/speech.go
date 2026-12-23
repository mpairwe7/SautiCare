package ivr

import (
	"context"

	"sautihealth.com/sauti/internal/assist"
)

// Speech is the optional landmark-assist hook. A nil Speech, or a session
// with the flag off, leaves the keypad Tool 1 path unchanged. Live caller
// capture is refused while the ethics gate is closed (ADR-0023, ADR-0053).
type Speech struct {
	Session *assist.Session
}

// OfferSynthetic runs the assist path on synthetic or harness audio. Live
// IVR audio must not be passed here while speech_assist is false.
func (s Speech) OfferSynthetic(ctx context.Context, audio []byte, language, wardID string) assist.Outcome {
	if s.Session == nil || (!s.Session.Enabled && !s.Session.DevSynthetic) {
		return assist.Outcome{Kind: assist.OutcomeKeypad, Keypad: true}
	}
	return s.Session.OfferLandmark(ctx, audio, language, wardID, assist.SourceSynthetic)
}

// FallbackKeypad reports whether the keypad landmark menu must run.
func FallbackKeypad(out assist.Outcome) bool {
	return out.UseKeypad()
}
