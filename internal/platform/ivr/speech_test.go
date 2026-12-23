package ivr

import (
	"context"
	"errors"
	"testing"

	"sautihealth.com/sauti/internal/assist"
)

type downASR struct{}

func (downASR) Transcribe(context.Context, []byte, string) (assist.Transcript, error) {
	return assist.Transcript{}, errors.New("down")
}

func TestSpeechNilUsesKeypad(t *testing.T) {
	var s Speech
	out := s.OfferSynthetic(context.Background(), []byte("a"), "en", "w01")
	if !out.UseKeypad() {
		t.Fatalf("nil speech = %+v", out)
	}
}

func TestSpeechASRDownFallsToKeypad(t *testing.T) {
	sess := &assist.Session{Enabled: true, Transcriber: downASR{}, Matcher: matchNone{}}
	out := Speech{Session: sess}.OfferSynthetic(context.Background(), []byte("a"), "en", "w01")
	if !FallbackKeypad(out) {
		t.Fatalf("ASR down = %+v", out)
	}
}

func TestSpeechDevSyntheticRunsWhileFlagOff(t *testing.T) {
	sess := &assist.Session{Enabled: false, DevSynthetic: true, Transcriber: downASR{}, Matcher: matchNone{}}
	out := Speech{Session: sess}.OfferSynthetic(context.Background(), []byte("a"), "en", "w01")
	if !FallbackKeypad(out) {
		t.Fatalf("dev synthetic ASR down = %+v, want keypad fallback", out)
	}
}

type matchNone struct{}

func (matchNone) Match(string, string) assist.Place { return assist.Place{} }
