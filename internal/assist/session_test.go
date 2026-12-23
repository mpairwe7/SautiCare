package assist

import (
	"context"
	"errors"
	"testing"
	"time"
)

type wardStub struct {
	places map[string]Place
}

func (w wardStub) Match(wardID, transcript string) Place {
	return w.places[wardID+"|"+transcript]
}

type failASR struct{}

func (failASR) Transcribe(context.Context, []byte, string) (Transcript, error) {
	return Transcript{}, errors.New("sidecar down")
}

func TestDisclosureHiddenWhenFlagOff(t *testing.T) {
	s := Session{Enabled: false}
	if got := s.Disclosure("en"); got != "" {
		t.Fatalf("flag-off disclosure = %q", got)
	}
}

func TestDisclosureWhenFlagOn(t *testing.T) {
	s := Session{Enabled: true}
	if got := s.Disclosure("en"); got == "" {
		t.Fatal("flag-on disclosure missing")
	}
}

func TestOfferReadsBackGazetteerMatch(t *testing.T) {
	inner := &stub{text: "Market"}
	s := Session{
		Enabled:     true,
		Transcriber: Gate{Enabled: true, Inner: inner},
		Matcher:     wardStub{places: map[string]Place{"w01|Market": {LandmarkID: "w01_l1", Name: "Market", Found: true}}},
	}
	audio := []byte("synthetic-wav")
	out := s.OfferLandmark(context.Background(), audio, "en", "w01", SourceSynthetic)
	if out.Kind != OutcomeReadBack || out.LandmarkID != "w01_l1" || out.ReadBack != "Market" {
		t.Fatalf("offer = %+v", out)
	}
	for _, b := range audio {
		if b != 0 {
			t.Fatal("audio was not discarded")
		}
	}
}

func TestUnmatchedTranscriptNeverDispatchesFreeText(t *testing.T) {
	inner := &stub{text: "somewhere invented"}
	s := Session{
		Enabled:     true,
		Transcriber: Gate{Enabled: true, Inner: inner},
		Matcher:     wardStub{places: map[string]Place{}},
	}
	out := s.OfferLandmark(context.Background(), []byte("synthetic"), "lg", "w01", SourceSynthetic)
	if out.Kind != OutcomeRetry || out.LandmarkID != "" {
		t.Fatalf("unmatched = %+v, want retry with no landmark id", out)
	}
}

func TestTwoFailuresFallBackToKeypad(t *testing.T) {
	inner := &stub{text: "Market"}
	s := Session{
		Enabled:     true,
		Transcriber: Gate{Enabled: true, Inner: inner},
		Matcher:     wardStub{places: map[string]Place{"w01|Market": {LandmarkID: "w01_l1", Name: "Market", Found: true}}},
	}
	first := s.OfferLandmark(context.Background(), []byte("a"), "en", "w01", SourceSynthetic)
	if first.Kind != OutcomeReadBack {
		t.Fatalf("first = %+v", first)
	}
	rej := s.Confirm("2")
	if rej.Kind != OutcomeRetry || rej.Failures != 1 {
		t.Fatalf("first reject = %+v", rej)
	}
	_ = s.OfferLandmark(context.Background(), []byte("b"), "en", "w01", SourceSynthetic)
	second := s.Confirm("2")
	if !second.UseKeypad() || second.Failures != 2 {
		t.Fatalf("second reject = %+v, want keypad", second)
	}
}

func TestConfirmAcceptsGazetteerIDOnly(t *testing.T) {
	inner := &stub{text: "Market"}
	s := Session{
		Enabled:     true,
		Transcriber: Gate{Enabled: true, Inner: inner},
		Matcher:     wardStub{places: map[string]Place{"w01|Market": {LandmarkID: "w01_l1", Name: "Market", Found: true}}},
	}
	_ = s.OfferLandmark(context.Background(), []byte("a"), "en", "w01", SourceSynthetic)
	got := s.Confirm("1")
	if got.Kind != OutcomeConfirmed || got.LandmarkID != "w01_l1" {
		t.Fatalf("confirm = %+v", got)
	}
}

func TestASRDownFallsToKeypad(t *testing.T) {
	s := Session{Enabled: true, Transcriber: failASR{}, Matcher: wardStub{}}
	out := s.OfferLandmark(context.Background(), []byte("a"), "en", "w01", SourceSynthetic)
	if !out.UseKeypad() {
		t.Fatalf("ASR down = %+v, want keypad", out)
	}
}

func TestLiveCaptureBlockedWhileEthicsClosed(t *testing.T) {
	inner := &stub{text: "Market"}
	s := Session{
		Enabled:     true,
		Transcriber: Gate{Enabled: true, Inner: inner},
		Matcher:     wardStub{places: map[string]Place{"w01|Market": {LandmarkID: "w01_l1", Name: "Market", Found: true}}},
	}
	out := s.OfferLandmark(context.Background(), []byte("live"), "en", "w01", SourceLive)
	if !out.UseKeypad() {
		t.Fatalf("live capture = %+v, want keypad", out)
	}
	if inner.called {
		t.Fatal("live caller audio reached ASR while ethics gate is closed")
	}
}

func TestFlagOffSessionUsesKeypad(t *testing.T) {
	inner := &stub{text: "Market"}
	s := Session{Enabled: false, Transcriber: inner, Matcher: wardStub{}}
	out := s.OfferLandmark(context.Background(), []byte("a"), "en", "w01", SourceSynthetic)
	if !out.UseKeypad() || inner.called {
		t.Fatalf("flag off = %+v called=%v", out, inner.called)
	}
}

type landmarkStub struct{ stub }

func (s *landmarkStub) Transcribe(ctx context.Context, audio []byte, language string) (Transcript, error) {
	tr, err := s.stub.Transcribe(ctx, audio, language)
	tr.LandmarkOnly = true
	return tr, err
}

func TestDevSyntheticSessionRunsWhileFlagOff(t *testing.T) {
	inner := &landmarkStub{stub: stub{text: "Market"}}
	s := Session{
		Enabled:      false,
		DevSynthetic: true,
		Transcriber:  inner,
		Matcher:      wardStub{places: map[string]Place{"w01|Market": {LandmarkID: "w01_l1", Name: "Market", Found: true}}},
	}
	out := s.OfferLandmark(context.Background(), []byte("synthetic"), "en", "w01", SourceSynthetic)
	if out.Kind != OutcomeReadBack || out.LandmarkID != "w01_l1" {
		t.Fatalf("dev synthetic = %+v", out)
	}
	if !inner.called {
		t.Fatal("dev synthetic session did not transcribe")
	}
	if got := s.Disclosure("en"); got != "" {
		t.Fatalf("dev synthetic disclosure = %q, want empty while speech_assist is off", got)
	}
	got := s.Confirm("1")
	if got.Kind != OutcomeConfirmed || got.LandmarkID != "w01_l1" {
		t.Fatalf("dev synthetic confirm = %+v", got)
	}
}

func TestDevSyntheticStillBlocksLiveCapture(t *testing.T) {
	inner := &landmarkStub{stub: stub{text: "Market"}}
	s := Session{
		Enabled:      false,
		DevSynthetic: true,
		Transcriber:  inner,
		Matcher:      wardStub{places: map[string]Place{"w01|Market": {LandmarkID: "w01_l1", Name: "Market", Found: true}}},
	}
	out := s.OfferLandmark(context.Background(), []byte("live"), "en", "w01", SourceLive)
	if !out.UseKeypad() {
		t.Fatalf("dev synthetic live = %+v, want keypad", out)
	}
	if inner.called {
		t.Fatal("live caller audio reached ASR on the DEV synthetic path")
	}
}

func TestSpeechTimeoutIsIndependent(t *testing.T) {
	if DefaultSpeechTimeout <= 3*time.Second {
		t.Fatalf("speech timeout %s sits inside the 3s ARI budget", DefaultSpeechTimeout)
	}
}

func TestNeverDecidesSeverity(t *testing.T) {
	// Outcome has no severity field; confirmation returns a landmark ID only.
	var o Outcome
	if o.Kind != OutcomeKeypad {
		t.Fatal("zero outcome")
	}
}
