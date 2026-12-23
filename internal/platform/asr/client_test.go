package asr

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"sautihealth.com/sauti/internal/assist"
	"sautihealth.com/sauti/internal/platform/egress"
)

func TestNewClientRefusesNonLoopbackAndReservedPorts(t *testing.T) {
	for _, raw := range []string{
		"https://huggingface.co/models",
		"http://8.8.8.8:8178",
		"http://127.0.0.1:8081",
		"http://127.0.0.1:8082",
		"http://127.0.0.1:8003",
		"http://127.0.0.1:18001",
		"http://127.0.0.1:8090",
		"not-a-url",
	} {
		if _, err := NewClient(raw, time.Second); err == nil {
			t.Errorf("NewClient(%q) succeeded, want error", raw)
		}
	}
}

func TestClientTranscribesOverLoopback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/transcribe" || r.Header.Get("X-Sauti-Synthetic") != "1" {
			http.Error(w, "bad", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"text": "Kalerwe market", "language": r.URL.Query().Get("language")})
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := c.Transcribe(context.Background(), SilentWAV(200*time.Millisecond), "lg")
	if err != nil {
		t.Fatal(err)
	}
	if tr.Text != "Kalerwe market" || !tr.LandmarkOnly {
		t.Fatalf("transcript = %+v", tr)
	}
}

func TestClientBusyAndEgress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"busy"}`))
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Transcribe(context.Background(), SilentWAV(100*time.Millisecond), "en")
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("busy = %v, want ErrBusy", err)
	}

	denied := &Client{endpoint: "http://example.com/v1/transcribe", http: egress.NewClient([]string{"127.0.0.1"}, time.Second), breaker: NewBreaker(3, time.Second)}
	_, err = denied.Transcribe(context.Background(), SilentWAV(100*time.Millisecond), "en")
	if err == nil || !strings.Contains(err.Error(), "allowlist") && !errors.Is(err, egress.ErrDenied) && !strings.Contains(err.Error(), "egress") {
		t.Fatalf("unlisted host = %v, want egress denial", err)
	}
}

func TestFlagOffGateDoesNotNeedClient(t *testing.T) {
	g := assist.Disabled()
	_, err := g.Transcribe(context.Background(), SilentWAV(100*time.Millisecond), "en")
	if !errors.Is(err, assist.ErrDisabled) {
		t.Fatalf("flag off = %v", err)
	}
}

func TestClientRefusesAutoLanguage(t *testing.T) {
	c, err := NewClient("http://127.0.0.1:8178", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Transcribe(context.Background(), SilentWAV(100*time.Millisecond), "auto")
	if !errors.Is(err, ErrLanguage) {
		t.Fatalf("auto = %v", err)
	}
}

func TestClientReadyRefusesForeignIdentity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "role": "ssra-asr", "identity": "SSRA-CX whisper"})
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Ready(context.Background()); !errors.Is(err, ErrIdentity) {
		t.Fatalf("foreign identity = %v", err)
	}
}

func TestClientReadyAcceptsDevIdentity(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"status": "ok", "role": "dev-test-asr",
			"identity": "DEV/TEST whisper.cpp quantization of OpenAI Whisper tiny; not Sunbird SALT",
		})
	}))
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Ready(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestBreakerOpensAfterFailures(t *testing.T) {
	b := NewBreaker(2, time.Minute)
	b.Failure()
	if b.Open() {
		t.Fatal("opened too early")
	}
	b.Failure()
	if !b.Open() {
		t.Fatal("did not open")
	}
	if err := b.Allow(); !errors.Is(err, ErrOpen) {
		t.Fatalf("Allow = %v", err)
	}
}

func TestSpeechTimeoutExceedsARIBudget(t *testing.T) {
	if DefaultSpeechTimeout <= 3*time.Second {
		t.Fatalf("speech timeout %s is inside the 3s ARI budget", DefaultSpeechTimeout)
	}
}
