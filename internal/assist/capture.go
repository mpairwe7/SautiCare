package assist

// Source is where landmark audio came from.
type Source int

const (
	// SourceSynthetic is development, testing, or harness audio. It is
	// never a live caller recording.
	SourceSynthetic Source = iota
	// SourceLive is a live IVR caller. Capture stays blocked until
	// speech_assist is true and EthicsAmendment is true.
	SourceLive
)

// AllowCapture permits synthetic audio always, and live caller audio only
// when speech_assist is true and a documented ethics amendment exists.
// While speech_assist is false, live callers are never recorded.
func AllowCapture(src Source, speechAssist, ethics bool) error {
	if src == SourceSynthetic {
		return nil
	}
	if speechAssist && ethics {
		return nil
	}
	return ErrLiveCapture
}

// LiveCaptureAllowed reports whether the voice line may capture a live
// caller. The repository keeps both gates closed.
func LiveCaptureAllowed(speechAssist bool) bool {
	return speechAssist && EthicsAmendment
}
