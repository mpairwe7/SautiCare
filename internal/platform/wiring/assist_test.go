package wiring

import (
	"context"
	"errors"
	"os"
	"testing"

	"sautihealth.com/sauti/internal/assist"
	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/location"
)

func TestBuildSpeechAssistFlagOffIsInert(t *testing.T) {
	b, err := config.Load(os.DirFS("../../../config"))
	if err != nil {
		t.Fatal(err)
	}
	if b.Flags.SpeechAssist {
		t.Fatal("repo speech_assist must stay false")
	}
	tr, err := BuildSpeechAssist(b, "dev", "http://127.0.0.1:8003")
	if err != nil {
		t.Fatal(err)
	}
	_, err = tr.Transcribe(t.Context(), []byte("synthetic"), "lg")
	if !errors.Is(err, assist.ErrDisabled) {
		t.Fatalf("flag-off transcribe = %v, want ErrDisabled", err)
	}
	if err := RefuseLiveSpeechAssist(b); err != nil {
		t.Fatal(err)
	}
	if err := SpeechHealth(b, "http://127.0.0.1:1")(t.Context()); err != nil {
		t.Fatalf("flag-off speech health contacted ASR: %v", err)
	}
}

func TestBuildSpeechAssistFlagOnRefusesProductionAndReservedPorts(t *testing.T) {
	b, err := config.Load(os.DirFS("../../../config"))
	if err != nil {
		t.Fatal(err)
	}
	b.Flags.SpeechAssist = true
	if _, err := BuildSpeechAssist(b, "production", asrURL()); err == nil {
		t.Fatal("production accepted speech_assist")
	}
	if _, err := BuildSpeechAssist(b, "dev", "http://127.0.0.1:8081"); err == nil {
		t.Fatal("KotevIQ port accepted")
	}
	if err := RefuseLiveSpeechAssist(b); !errors.Is(err, ErrSpeechAssistNotLive) {
		t.Fatalf("RefuseLiveSpeechAssist = %v", err)
	}
}

func TestBuildSpeechSessionMatchesCallerWardOnly(t *testing.T) {
	b, err := config.Load(os.DirFS("../../../config"))
	if err != nil {
		t.Fatal(err)
	}
	b.Flags.SpeechAssist = true
	gaz, err := location.ParseFile([]byte(`
version: "test-1"
status: placeholder
wards:
  - id: w01
    name: {en: "Test Ward 1", lg: "Test Ward 1"}
    centre: {lat: 0.3800, lon: 32.5600}
  - id: w02
    name: {en: "Test Ward 2", lg: "Test Ward 2"}
    centre: {lat: 0.3950, lon: 32.5650}
landmarks:
  - id: w01_l1
    ward: w01
    name: {en: "Market", lg: "Akatale"}
    point: {lat: 0.3812, lon: 32.5588}
    menu: 1
`))
	if err != nil {
		t.Fatal(err)
	}
	inner := stubASR{text: "Market"}
	sess := BuildSpeechSession(b, assist.Gate{Enabled: true, Inner: inner}, gaz)
	out := sess.OfferLandmark(t.Context(), []byte("synthetic"), "en", "w01", assist.SourceSynthetic)
	if out.Kind != assist.OutcomeReadBack || out.LandmarkID != "w01_l1" {
		t.Fatalf("w01 = %+v", out)
	}
	miss := sess.OfferLandmark(t.Context(), []byte("synthetic"), "en", "w02", assist.SourceSynthetic)
	if miss.LandmarkID != "" {
		t.Fatalf("w02 accepted a w01 landmark: %+v", miss)
	}
}

func TestBuildDevSyntheticSpeechSessionRefusesProduction(t *testing.T) {
	gaz, err := location.ParseFile([]byte(`
version: "test-1"
status: placeholder
wards:
  - id: w01
    name: {en: "Test Ward 1", lg: "Test Ward 1"}
    centre: {lat: 0.3800, lon: 32.5600}
landmarks:
  - id: w01_l1
    ward: w01
    name: {en: "Market", lg: "Akatale"}
    point: {lat: 0.3812, lon: 32.5588}
    menu: 1
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := BuildDevSyntheticSpeechSession("production", asrURL(), gaz); !errors.Is(err, ErrDevSyntheticRefused) {
		t.Fatalf("production = %v, want ErrDevSyntheticRefused", err)
	}
	if _, err := BuildDevSyntheticSpeechSession("dev", "http://127.0.0.1:8081", gaz); err == nil {
		t.Fatal("KotevIQ port accepted")
	}
}

func TestBuildDevSyntheticSpeechSessionIgnoresSpeechAssistFlag(t *testing.T) {
	b, err := config.Load(os.DirFS("../../../config"))
	if err != nil {
		t.Fatal(err)
	}
	if b.Flags.SpeechAssist {
		t.Fatal("repo speech_assist must stay false")
	}
	gaz, err := location.ParseFile([]byte(`
version: "test-1"
status: placeholder
wards:
  - id: w01
    name: {en: "Test Ward 1", lg: "Test Ward 1"}
    centre: {lat: 0.3800, lon: 32.5600}
landmarks:
  - id: w01_l1
    ward: w01
    name: {en: "Market", lg: "Akatale"}
    point: {lat: 0.3812, lon: 32.5588}
    menu: 1
`))
	if err != nil {
		t.Fatal(err)
	}
	sess, err := BuildDevSyntheticSpeechSession("dev", asrURL(), gaz)
	if err != nil {
		t.Fatal(err)
	}
	if sess.Enabled {
		t.Fatal("DEV synthetic session must not set speech_assist Enabled")
	}
	if !sess.DevSynthetic {
		t.Fatal("DEV synthetic session was not labeled")
	}
	if assist.LiveCaptureAllowed(b.Flags.SpeechAssist) {
		t.Fatal("live capture must stay blocked")
	}
}

func asrURL() string { return "http://127.0.0.1:8178" }

type stubASR struct{ text string }

func (s stubASR) Transcribe(context.Context, []byte, string) (assist.Transcript, error) {
	return assist.Transcript{Text: s.text, Language: "en", LandmarkOnly: true}, nil
}
