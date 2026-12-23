package asr

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeModel(t *testing.T, body []byte) (path, sum string) {
	t.Helper()
	dir := t.TempDir()
	path = filepath.Join(dir, DevFilename)
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(body)
	return path, hex.EncodeToString(h[:])
}

func warmedSidecar(t *testing.T, cfg SidecarConfig) *Sidecar {
	t.Helper()
	s, err := NewSidecar(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Warmup(context.Background()); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSidecarHealthAndTranscribe(t *testing.T) {
	path, sum := writeModel(t, []byte("dev-test-weights"))
	s := warmedSidecar(t, SidecarConfig{
		Listen: "127.0.0.1:0", ModelPath: path, WantSHA256: sum,
		Engine: StubEngine{}, RequireSynth: true, Timeout: time.Second,
	})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)

	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz = %d", resp.StatusCode)
	}

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/transcribe?language=en", bytes.NewReader(SilentWAV(200*time.Millisecond)))
	req.Header.Set("X-Sauti-Synthetic", "1")
	got, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer got.Body.Close()
	if got.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(got.Body)
		t.Fatalf("transcribe = %d %s", got.StatusCode, b)
	}
	var reply map[string]string
	if err := json.NewDecoder(got.Body).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	if reply["text"] != "synthetic landmark" {
		t.Fatalf("text = %q", reply["text"])
	}

	metricsResp, err := http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer metricsResp.Body.Close()
	metricsBody, _ := io.ReadAll(metricsResp.Body)
	for _, want := range []string{"sauti_asr_dev_requests_total", "sauti_asr_dev_ready 1", "sauti_asr_dev_duration_seconds_count"} {
		if !strings.Contains(string(metricsBody), want) {
			t.Errorf("sidecar metrics missing %q:\n%s", want, metricsBody)
		}
	}
}

func TestSidecarRejectsMissingPinAndNonSynthetic(t *testing.T) {
	path, _ := writeModel(t, []byte("dev-test-weights"))
	if _, err := NewSidecar(SidecarConfig{ModelPath: path, WantSHA256: DevSHA256, Engine: StubEngine{}}); err == nil {
		t.Fatal("mismatched sha256 accepted")
	}
	if _, err := NewSidecar(SidecarConfig{Listen: "0.0.0.0:8178", ModelPath: path, Engine: StubEngine{}, AllowStub: true}); err == nil {
		t.Fatal("non-loopback bind accepted")
	}
	if _, err := NewSidecar(SidecarConfig{Listen: "127.0.0.1:8081", ModelPath: path, Engine: StubEngine{}, AllowStub: true}); err == nil {
		t.Fatal("KotevIQ listen port accepted")
	}

	sumPath, sum := writeModel(t, []byte("ok"))
	s := warmedSidecar(t, SidecarConfig{ModelPath: sumPath, WantSHA256: sum, Engine: StubEngine{}, RequireSynth: true})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	resp, err := http.Post(srv.URL+"/v1/transcribe?language=en", "audio/wav", bytes.NewReader(SilentWAV(100*time.Millisecond)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("non-synthetic = %d, want 403", resp.StatusCode)
	}
}

func TestSidecarBusyAndTimeout(t *testing.T) {
	path, sum := writeModel(t, []byte("busy-weights"))
	slow := &SlowEngine{Started: make(chan struct{})}
	s, err := NewSidecar(SidecarConfig{
		ModelPath: path, WantSHA256: sum, Engine: slow, Timeout: 50 * time.Millisecond, RequireSynth: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	s.warmed.Store(true) // SlowEngine cannot warm up; mark ready for the busy path.
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)

	wav := SilentWAV(100 * time.Millisecond)
	done := make(chan int, 1)
	go func() {
		req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/transcribe?language=en", bytes.NewReader(wav))
		req.Header.Set("X-Sauti-Synthetic", "1")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			done <- 0
			return
		}
		resp.Body.Close()
		done <- resp.StatusCode
	}()
	select {
	case <-slow.Started:
	case <-time.After(time.Second):
		t.Fatal("slow engine did not start")
	}
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/transcribe?language=en", bytes.NewReader(wav))
	req.Header.Set("X-Sauti-Synthetic", "1")
	busy, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	busy.Body.Close()
	if busy.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("concurrent = %d, want 503 busy", busy.StatusCode)
	}
	select {
	case code := <-done:
		if code != http.StatusGatewayTimeout {
			t.Fatalf("first request = %d, want 504 timeout", code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout request hung")
	}
}

func TestLocalFilesOnlyDoesNotNeedNetwork(t *testing.T) {
	_, err := NewSidecar(SidecarConfig{ModelPath: filepath.Join(t.TempDir(), "missing.bin"), Engine: StubEngine{}})
	if err == nil {
		t.Fatal("missing local model accepted")
	}
}

func TestStubEngineReady(t *testing.T) {
	if err := (StubEngine{}).Ready(); err != nil {
		t.Fatal(err)
	}
	if _, err := (StubEngine{}).TranscribeFile(context.Background(), filepath.Join(t.TempDir(), "nope.wav"), "en"); err == nil {
		t.Fatal("missing wav accepted")
	}
}

func TestSidecarRefusesAutoLanguageAndLongAudio(t *testing.T) {
	path, sum := writeModel(t, []byte("lang-weights"))
	s := warmedSidecar(t, SidecarConfig{ModelPath: path, WantSHA256: sum, Engine: StubEngine{}, RequireSynth: true})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/transcribe?language=auto", bytes.NewReader(SilentWAV(100*time.Millisecond)))
	req.Header.Set("X-Sauti-Synthetic", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("auto language = %d", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, srv.URL+"/v1/transcribe?language=en", bytes.NewReader(SilentWAV(9*time.Second)))
	req.Header.Set("X-Sauti-Synthetic", "1")
	long, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	long.Body.Close()
	if long.StatusCode != http.StatusBadRequest {
		t.Fatalf("long audio = %d", long.StatusCode)
	}
}

type delayEngine struct{ d time.Duration }

func (e delayEngine) Ready() error { return nil }

func (e delayEngine) TranscribeFile(ctx context.Context, _, _ string) (string, error) {
	timer := time.NewTimer(e.d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return "synthetic landmark", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func TestWarmupSucceedsWhenRequestTimeoutIsShort(t *testing.T) {
	path, sum := writeModel(t, []byte("warm-short-timeout"))
	s, err := NewSidecar(SidecarConfig{
		ModelPath: path, WantSHA256: sum, Engine: delayEngine{d: 80 * time.Millisecond},
		Timeout: 50 * time.Millisecond, RequireSynth: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Warmup(context.Background()); err != nil {
		t.Fatalf("warm-up with short request timeout: %v", err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/transcribe?language=en", bytes.NewReader(SilentWAV(100*time.Millisecond)))
	req.Header.Set("X-Sauti-Synthetic", "1")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusGatewayTimeout {
		t.Fatalf("short request timeout = %d, want 504", resp.StatusCode)
	}
}

func TestSidecarDurationHistogramRecordsSeconds(t *testing.T) {
	path, sum := writeModel(t, []byte("duration-weights"))
	s := warmedSidecar(t, SidecarConfig{
		Listen: "127.0.0.1:0", ModelPath: path, WantSHA256: sum,
		Engine: delayEngine{d: 40 * time.Millisecond}, RequireSynth: true, Timeout: time.Second,
	})
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)

	req, _ := http.NewRequest(http.MethodPost, srv.URL+"/v1/transcribe?language=en", bytes.NewReader(SilentWAV(100*time.Millisecond)))
	req.Header.Set("X-Sauti-Synthetic", "1")
	got, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	got.Body.Close()
	if got.StatusCode != http.StatusOK {
		t.Fatalf("transcribe = %d", got.StatusCode)
	}

	metricsResp, err := http.Get(srv.URL + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer metricsResp.Body.Close()
	body, _ := io.ReadAll(metricsResp.Body)
	sumLine := ""
	for _, line := range strings.Split(string(body), "\n") {
		if strings.HasPrefix(line, "sauti_asr_dev_duration_seconds_sum ") {
			sumLine = line
			break
		}
	}
	if sumLine == "" {
		t.Fatalf("duration sum missing:\n%s", body)
	}
	var seconds float64
	if _, err := fmt.Sscanf(sumLine, "sauti_asr_dev_duration_seconds_sum %f", &seconds); err != nil {
		t.Fatal(err)
	}
	if seconds < 0.03 {
		t.Fatalf("duration histogram recorded %g s; want at least the engine delay in seconds\n%s", seconds, body)
	}
}

func TestHealthUnreadyUntilWarmup(t *testing.T) {
	path, sum := writeModel(t, []byte("warm-weights"))
	s, err := NewSidecar(SidecarConfig{ModelPath: path, WantSHA256: sum, Engine: StubEngine{}})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("pre-warmup health = %d", resp.StatusCode)
	}
}
