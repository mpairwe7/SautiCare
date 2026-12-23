package wiring

import (
	"context"
	"errors"
	"fmt"
	"time"

	"sautihealth.com/sauti/internal/assist"
	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/platform/asr"
	"sautihealth.com/sauti/internal/platform/health"
)

// ErrSpeechAssistNotLive reports that speech_assist is on, but live caller
// use is still gated: the IVR cannot record (ADR-0023), ethics amendment is
// outstanding, and production needs the in-country SALT GPU stack.
var ErrSpeechAssistNotLive = errors.New("wiring: speech_assist is on, but live IVR speech assist is not enabled")

// SpeechTimeout is the speech-assist deadline. It is independent of the
// IVR ARI operation budget (3 s).
const SpeechTimeout = 8 * time.Second

// fileMatcher matches a transcript only inside one gazetteer ward.
type fileMatcher struct{ file location.File }

func (m fileMatcher) Match(wardID, transcript string) assist.Place {
	hit := m.file.MatchInWard(wardID, transcript)
	if !hit.Found {
		return assist.Place{}
	}
	name := hit.LandmarkID
	if l, ok := m.file.Landmark(hit.LandmarkID); ok {
		name = l.Name.EN
	}
	return assist.Place{LandmarkID: hit.LandmarkID, Name: name, Found: true}
}

// BuildSpeechAssist returns the speech-assist port. While speech_assist is
// false the adapter is inert and no ASR URL is contacted. Turning the flag
// on does not enable live caller recording in this revision.
func BuildSpeechAssist(cfg config.Bundle, senv, asrURL string) (assist.Transcriber, error) {
	if !cfg.Flags.SpeechAssist {
		return assist.Disabled(), nil
	}
	if senv == "production" {
		return nil, fmt.Errorf("%w: production needs the approved in-country SALT stack, not the DEV/TEST GGUF sidecar", ErrSpeechAssistNotLive)
	}
	if asrURL == "" {
		asrURL = asr.DefaultURL
	}
	client, err := asr.NewClient(asrURL, SpeechTimeout)
	if err != nil {
		return nil, err
	}
	// The client exists for synthetic DEV/TEST checks. Live IVR audio is
	// still unavailable because the ARI client cannot record and the
	// ethics gate is closed.
	return assist.Gate{Enabled: true, Inner: client}, nil
}

// BuildSpeechSession returns a landmark session for synthetic DEV/TEST
// audio. Live IVR capture stays blocked.
func BuildSpeechSession(cfg config.Bundle, tr assist.Transcriber, gaz location.File) assist.Session {
	return assist.Session{
		Enabled:       cfg.Flags.SpeechAssist,
		Transcriber:   tr,
		Matcher:       fileMatcher{file: gaz},
		SpeechTimeout: SpeechTimeout,
	}
}

// ErrDevSyntheticRefused reports that the labeled local synthetic speech
// path was asked to run outside development or testing.
var ErrDevSyntheticRefused = errors.New("wiring: DEV synthetic speech is refused outside SAUTI_ENV=dev or test")

// BuildDevSyntheticSpeechSession activates the AIR-004 session on synthetic
// audio in development and testing while speech_assist stays false. It talks
// to the loopback DEV/TEST sidecar, never to production SALT, and never
// enables live IVR capture.
func BuildDevSyntheticSpeechSession(senv, asrURL string, gaz location.File) (assist.Session, error) {
	if senv != "dev" && senv != "test" {
		return assist.Session{}, fmt.Errorf("%w (got %q)", ErrDevSyntheticRefused, senv)
	}
	if asrURL == "" {
		asrURL = asr.DefaultURL
	}
	client, err := asr.NewClient(asrURL, SpeechTimeout)
	if err != nil {
		return assist.Session{}, err
	}
	return assist.Session{
		Enabled:       false,
		DevSynthetic:  true,
		Transcriber:   client,
		Matcher:       fileMatcher{file: gaz},
		SpeechTimeout: SpeechTimeout,
	}, nil
}

// RefuseLiveSpeechAssist is called by ivr-controller: even with the flag on,
// the voice line must not start a speech path until recording, ethics and
// production serving gates close.
func RefuseLiveSpeechAssist(cfg config.Bundle) error {
	if cfg.Flags.SpeechAssist {
		return ErrSpeechAssistNotLive
	}
	if assist.LiveCaptureAllowed(cfg.Flags.SpeechAssist) {
		return ErrSpeechAssistNotLive
	}
	return nil
}

// SpeechHealth is an optional probe for /speechz. A down sidecar must not
// fail IVR /readyz: keypad Tool 1 remains the required path.
func SpeechHealth(cfg config.Bundle, asrURL string) health.Check {
	return func(ctx context.Context) error {
		if !cfg.Flags.SpeechAssist {
			return nil
		}
		if asrURL == "" {
			asrURL = asr.DefaultURL
		}
		c, err := asr.NewClient(asrURL, SpeechTimeout)
		if err != nil {
			return err
		}
		return c.Ready(ctx)
	}
}
