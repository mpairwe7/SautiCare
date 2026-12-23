package assist

import (
	"context"
	"errors"
	"testing"
)

type stub struct {
	called bool
	text   string
}

func (s *stub) Transcribe(context.Context, []byte, string) (Transcript, error) {
	s.called = true
	return Transcript{Text: s.text, Language: "en"}, nil
}

func TestFlagOffNeverCallsInner(t *testing.T) {
	inner := &stub{text: "Kalerwe market"}
	g := Gate{Enabled: false, Inner: inner}
	_, err := g.Transcribe(context.Background(), []byte("synthetic"), "lg")
	if !errors.Is(err, ErrDisabled) {
		t.Fatalf("Transcribe = %v, want ErrDisabled", err)
	}
	if inner.called {
		t.Fatal("flag-off gate contacted the ASR adapter")
	}
}

func TestDisabledHelperIsInert(t *testing.T) {
	_, err := Disabled().Transcribe(context.Background(), []byte("synthetic"), "en")
	if !errors.Is(err, ErrDisabled) {
		t.Fatalf("Disabled() = %v, want ErrDisabled", err)
	}
}

func TestFlagOnMarksLandmarkOnly(t *testing.T) {
	inner := &stub{text: "Kalerwe market"}
	g := Gate{Enabled: true, Inner: inner}
	tr, err := g.Transcribe(context.Background(), []byte("synthetic"), "lg")
	if err != nil {
		t.Fatal(err)
	}
	if !inner.called {
		t.Fatal("flag-on gate did not call the adapter")
	}
	if !tr.LandmarkOnly || tr.Text != "Kalerwe market" {
		t.Fatalf("transcript = %+v, want landmark-only Kalerwe market", tr)
	}
}

func TestGateRefusesAutoLanguage(t *testing.T) {
	inner := &stub{text: "Market"}
	g := Gate{Enabled: true, Inner: inner}
	_, err := g.Transcribe(context.Background(), []byte("synthetic"), "auto")
	if !errors.Is(err, ErrLanguage) {
		t.Fatalf("auto language = %v, want ErrLanguage", err)
	}
	if inner.called {
		t.Fatal("auto language reached the adapter")
	}
}
