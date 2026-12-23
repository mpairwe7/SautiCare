package asr

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/obshttp"
)

const (
	maxAudioBytes   = 2 << 20
	defaultTimeout  = 8 * time.Second
	healthPath      = "/healthz"
	transcribePath  = "/v1/transcribe"
	metricsPath     = "/metrics"
	syntheticHeader = "X-Sauti-Synthetic"
)

func warmupBudget(requestTimeout time.Duration) time.Duration {
	if requestTimeout < defaultTimeout {
		return defaultTimeout
	}
	return requestTimeout
}

// Engine transcribes a local WAV path. Implementations must not call the
// network and must not persist caller audio beyond the temporary file the
// sidecar deletes.
type Engine interface {
	TranscribeFile(ctx context.Context, wavPath, language string) (text string, err error)
	Ready() error
}

// SidecarConfig configures the loopback development sidecar.
type SidecarConfig struct {
	Listen       string
	ModelPath    string
	WantSHA256   string
	Timeout      time.Duration
	Engine       Engine
	AllowStub    bool
	RequireSynth bool
}

// Sidecar serves health and transcription on loopback only.
type Sidecar struct {
	cfg    SidecarConfig
	busy   chan struct{}
	model  string
	digest string
	warmed atomic.Bool
	reg    *metrics.Registry
	reqs   *metrics.Counter
	errs   *metrics.Counter
	busyN  *metrics.Counter
	ready  *metrics.Gauge
	dur    *metrics.Histogram
}

// NewSidecar verifies the local model pin (local_files_only) and prepares
// the handler. It never downloads weights.
func NewSidecar(cfg SidecarConfig) (*Sidecar, error) {
	if cfg.Listen == "" {
		cfg.Listen = DefaultListen
	}
	host, _, err := net.SplitHostPort(cfg.Listen)
	if err != nil {
		return nil, fmt.Errorf("asr: listen address: %w", err)
	}
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, fmt.Errorf("asr: sidecar must bind loopback, got %q", cfg.Listen)
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.WantSHA256 == "" {
		cfg.WantSHA256 = DevSHA256
	}
	if cfg.Engine == nil {
		return nil, errors.New("asr: sidecar needs an engine")
	}
	if _, port, splitErr := net.SplitHostPort(cfg.Listen); splitErr == nil {
		if err := refuseForeignOrReserved("127.0.0.1", port); err != nil {
			return nil, err
		}
	}
	reg := metrics.NewRegistry()
	s := &Sidecar{
		cfg: cfg, busy: make(chan struct{}, 1),
		reg:   reg,
		reqs:  reg.Counter("sauti_asr_dev_requests_total", "DEV/TEST ASR transcribe requests."),
		errs:  reg.Counter("sauti_asr_dev_errors_total", "DEV/TEST ASR transcribe failures, timeouts and busy rejects."),
		busyN: reg.Counter("sauti_asr_dev_busy_total", "DEV/TEST ASR requests refused because the sidecar was busy."),
		ready: reg.Gauge("sauti_asr_dev_ready", "1 when the DEV/TEST sidecar has warmed up."),
		dur:   reg.Histogram("sauti_asr_dev_duration_seconds", "DEV/TEST ASR transcribe duration in seconds."),
	}
	if err := s.verifyModel(); err != nil {
		if cfg.AllowStub {
			s.model = cfg.ModelPath
			s.digest = "stub"
		} else {
			return nil, err
		}
	}
	return s, nil
}

func (s *Sidecar) verifyModel() error {
	if s.cfg.ModelPath == "" {
		return errors.New("asr: model path is required (local_files_only; no download)")
	}
	f, err := os.Open(s.cfg.ModelPath)
	if err != nil {
		return fmt.Errorf("asr: local model missing: %w", err)
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return fmt.Errorf("asr: hash model: %w", err)
	}
	sum := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(sum, s.cfg.WantSHA256) {
		return fmt.Errorf("asr: model sha256 %s does not match pin %s", sum, s.cfg.WantSHA256)
	}
	if n == 0 {
		return errors.New("asr: model file is empty")
	}
	s.model = s.cfg.ModelPath
	s.digest = sum
	return nil
}

// Handler returns the sidecar mux.
func (s *Sidecar) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(healthPath, s.health)
	mux.HandleFunc(transcribePath, s.transcribe)
	mux.Handle(metricsPath, s.reg.Handler())
	return obshttp.Wrap(mux, obshttp.Options{Registry: s.reg, Service: "asr-sidecar-dev"})
}

func (s *Sidecar) health(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	if err := s.cfg.Engine.Ready(); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "fail", "error": "engine"})
		return
	}
	if !s.warmed.Load() {
		s.ready.Set(0)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "fail", "error": "warming"})
		return
	}
	s.ready.Set(1)
	writeJSON(w, http.StatusOK, map[string]string{
		"status":     "ok",
		"role":       "dev-test-asr",
		"model_file": filepath.Base(s.model),
		"sha256":     s.digest,
		"identity":   "DEV/TEST whisper.cpp quantization of OpenAI Whisper tiny; not Sunbird SALT",
		"revision":   DevRevision,
		"repo_id":    DevRepoID,
	})
}

func (s *Sidecar) transcribe(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	s.reqs.Add(1)
	defer func() { s.dur.Observe(time.Since(start).Seconds()) }()
	if r.Method != http.MethodPost {
		s.errs.Add(1)
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	if s.cfg.RequireSynth && r.Header.Get(syntheticHeader) != "1" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "synthetic audio only"})
		return
	}
	select {
	case s.busy <- struct{}{}:
		defer func() { <-s.busy }()
	default:
		s.busyN.Add(1)
		s.errs.Add(1)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "busy"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAudioBytes)
	audio, err := io.ReadAll(r.Body)
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "audio too large"})
		return
	}
	if len(audio) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty audio"})
		return
	}
	if err := CheckLandmarkAudio(audio); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "landmark audio"})
		return
	}
	lang := r.URL.Query().Get("language")
	if err := CheckLanguage(lang); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "language"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.cfg.Timeout)
	defer cancel()

	tmp, err := os.CreateTemp("", "sauti-asr-*.wav")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "temp"})
		return
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if _, err := tmp.Write(audio); err != nil {
		_ = tmp.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "temp write"})
		return
	}
	if err := tmp.Close(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "temp close"})
		return
	}

	text, err := s.cfg.Engine.TranscribeFile(ctx, tmpName, lang)
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		s.errs.Add(1)
		writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": "timeout"})
		return
	}
	if err != nil {
		s.errs.Add(1)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "transcribe"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text, "language": lang})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// Warmup runs one silent transcription so the first caller is not the
// warm-up. Health stays unready until Warmup succeeds.
func (s *Sidecar) Warmup(ctx context.Context) error {
	if err := s.cfg.Engine.Ready(); err != nil {
		return err
	}
	tmp, err := os.CreateTemp("", "sauti-asr-warm-*.wav")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err := tmp.Write(SilentWAV(200 * time.Millisecond)); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Warm-up may outlast a short request timeout. Keep the request budget
	// for /v1/transcribe so a slow CPU model can still become ready, then
	// enforce the configured deadline on caller-facing requests.
	wctx, cancel := context.WithTimeout(ctx, warmupBudget(s.cfg.Timeout))
	defer cancel()
	if _, err := s.cfg.Engine.TranscribeFile(wctx, name, "en"); err != nil {
		return fmt.Errorf("asr: warm-up: %w", err)
	}
	s.warmed.Store(true)
	s.ready.Set(1)
	return nil
}

// ListenAndServe binds the sidecar on its loopback address.
func (s *Sidecar) ListenAndServe() error {
	srv := &http.Server{
		Addr:              s.cfg.Listen,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       s.cfg.Timeout + 2*time.Second,
		WriteTimeout:      s.cfg.Timeout + 2*time.Second,
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", s.cfg.Listen)
	if err != nil {
		return err
	}
	return srv.Serve(ln)
}

// StubEngine is a development fake used when whisper-cli is absent. It never
// claims SALT identity.
type StubEngine struct{}

func (StubEngine) Ready() error { return nil }

func (StubEngine) TranscribeFile(_ context.Context, wavPath, _ string) (string, error) {
	if _, err := os.Stat(wavPath); err != nil { //nolint:gosec // G703: path is the sidecar's own temp WAV, not request input
		return "", err
	}
	return "synthetic landmark", nil
}

// WhisperCLIEngine shells out to a local whisper-cli / whisper.cpp binary.
type WhisperCLIEngine struct {
	Bin       string
	ModelPath string
	Threads   int
}

func (e WhisperCLIEngine) Ready() error {
	if e.Bin == "" {
		return errors.New("asr: whisper binary is not configured")
	}
	if _, err := exec.LookPath(e.Bin); err != nil {
		if _, statErr := os.Stat(e.Bin); statErr != nil {
			return fmt.Errorf("asr: whisper binary %q not found", e.Bin)
		}
	}
	if e.ModelPath == "" {
		return errors.New("asr: model path is required")
	}
	if _, err := os.Stat(e.ModelPath); err != nil {
		return fmt.Errorf("asr: model: %w", err)
	}
	return nil
}

func (e WhisperCLIEngine) TranscribeFile(ctx context.Context, wavPath, language string) (string, error) {
	args := []string{"-m", e.ModelPath, "-f", wavPath, "-nt", "-np"}
	if e.Threads > 0 {
		args = append(args, "-t", fmt.Sprintf("%d", e.Threads))
	}
	if err := CheckLanguage(language); err != nil {
		return "", err
	}
	args = append(args, "-l", language)
	cmd := exec.CommandContext(ctx, e.Bin, args...) //nolint:gosec // G204: Bin is operator-configured; wavPath is the sidecar temp file
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// SlowEngine blocks until the context ends. Tests use it for timeout.
type SlowEngine struct {
	Started chan struct{}
	once    sync.Once
}

func (e *SlowEngine) Ready() error { return nil }

func (e *SlowEngine) TranscribeFile(ctx context.Context, _, _ string) (string, error) {
	e.once.Do(func() {
		if e.Started != nil {
			close(e.Started)
		}
	})
	<-ctx.Done()
	return "", ctx.Err()
}
