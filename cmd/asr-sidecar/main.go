// Command asr-sidecar serves development and testing transcription on
// loopback. It loads a pinned local whisper.cpp quantization, never
// downloads weights at runtime (local_files_only), never falls back to a
// cloud ASR, and refuses production. It is not the SautiCare production
// SALT stack and it is not an SSRA-CX service (ADR-0052).
//
// Environment:
//
//	SAUTI_ENV                 dev | test (production refused)
//	SAUTI_ASR_LISTEN          loopback listen address (default 127.0.0.1:8178)
//	SAUTI_ASR_MODEL_PATH      local ggml/GGUF file (required unless stub)
//	SAUTI_ASR_MODEL_SHA256    expected sha256 (default pinned DEV tiny-q5_1)
//	SAUTI_ASR_WHISPER_BIN     whisper-cli path (optional)
//	SAUTI_ASR_ENGINE          whisper | stub (stub is DEV/TEST only)
//	SAUTI_ASR_TIMEOUT         per-request timeout (default 8s)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"time"

	"sautihealth.com/sauti/internal/platform/asr"
	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/logging"
)

func main() {
	log := slog.New(logging.NewHandler(os.Stderr, slog.LevelInfo))
	if err := run(log); err != nil {
		log.Error("asr-sidecar stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	senv, err := env.Environment()
	if err != nil {
		return err
	}
	if senv == "production" {
		return errors.New("asr-sidecar: development/testing only; production uses the in-country SALT GPU stack (ADR-0052)")
	}
	timeout := 8 * time.Second
	if v := os.Getenv("SAUTI_ASR_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("asr-sidecar: SAUTI_ASR_TIMEOUT: %w", err)
		}
		timeout = d
	}
	engineName := env.Default("SAUTI_ASR_ENGINE", "whisper")
	modelPath := env.Default("SAUTI_ASR_MODEL_PATH", "var/asr-models/"+asr.DevFilename)
	want := env.Default("SAUTI_ASR_MODEL_SHA256", asr.DevSHA256)

	var engine asr.Engine
	allowStub := false
	switch engineName {
	case "stub":
		engine = asr.StubEngine{}
		allowStub = true
		log.Info("asr-sidecar using stub engine; DEV/TEST wiring only, not a speech model")
	case "whisper":
		bin := env.Default("SAUTI_ASR_WHISPER_BIN", lookWhisper())
		engine = asr.WhisperCLIEngine{Bin: bin, ModelPath: modelPath, Threads: 4}
	default:
		return fmt.Errorf("asr-sidecar: SAUTI_ASR_ENGINE must be whisper or stub, got %q", engineName)
	}

	sc, err := asr.NewSidecar(asr.SidecarConfig{
		Listen:       env.Default("SAUTI_ASR_LISTEN", asr.DefaultListen),
		ModelPath:    modelPath,
		WantSHA256:   want,
		Timeout:      timeout,
		Engine:       engine,
		AllowStub:    allowStub,
		RequireSynth: true,
	})
	if err != nil {
		return err
	}
	if err := engine.Ready(); err != nil {
		return err
	}
	if err := sc.Warmup(context.Background()); err != nil {
		return err
	}
	log.Info("asr-sidecar listening",
		"addr", env.Default("SAUTI_ASR_LISTEN", asr.DefaultListen),
		"engine", engineName,
		"model", modelPath,
		"identity", "DEV/TEST whisper.cpp quantization; not Sunbird SALT",
	)
	return sc.ListenAndServe()
}

func lookWhisper() string {
	for _, name := range []string{"whisper-cli", "whisper-cpp"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return "whisper-cli"
}
