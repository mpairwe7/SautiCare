package main

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/intake"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/platform/ivr"
)

func TestCheckProductionVoice(t *testing.T) {
	t.Setenv("SAUTI_ARI_DIAL", "")
	t.Setenv("SAUTI_ARI_CALLER_ID", "")
	t.Setenv("SAUTI_COORDINATOR_DIAL", "")
	t.Setenv("SAUTI_COORDINATOR_BACKUP_DIAL", "")
	t.Setenv("SAUTI_ENV", "production")
	t.Setenv("SAUTI_CONFIG_DIR", "../../config")
	t.Setenv("SAUTI_PROMPTS_CATALOGUE", "../../telephony/prompts/catalogue.yaml")
	if err := run(slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), "SAUTI_ARI_DIAL") {
		t.Fatalf("started without a way to ring anybody: %v", err)
	}
	const free = "0800 123 456"
	dir := t.TempDir()
	placeholder := filepath.Join(dir, "placeholder.yaml")
	if err := os.WriteFile(placeholder, []byte("status: placeholder\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkProductionVoice(free, read(t, placeholder), dir); err == nil || !strings.Contains(err.Error(), "SAUTI_ARI_DIAL") {
		t.Fatalf("missing dial: %v", err)
	}
	t.Setenv("SAUTI_ARI_DIAL", "PJSIP/{number}@sauti-trunk")
	t.Setenv("SAUTI_ARI_CALLER_ID", "+256800123456")
	t.Setenv("SAUTI_COORDINATOR_DIAL", "PJSIP/sauti-coordinators")
	t.Setenv("SAUTI_COORDINATOR_BACKUP_DIAL", "PJSIP/sauti-coordinators-backup")
	if err := checkProductionVoice(free, read(t, placeholder), dir); err == nil || !strings.Contains(err.Error(), "recorded prompts") {
		t.Fatalf("placeholder catalogue: %v", err)
	}
	recorded := filepath.Join(dir, "recorded.yaml")
	if err := os.WriteFile(recorded, []byte("status: recorded\nsounds: [sauti/en/danger, sauti/lg/danger]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The catalogue says "recorded"; the files must be there (F-62).
	for _, id := range []string{"en", "lg"} {
		if err := os.MkdirAll(filepath.Join(dir, "sauti", id), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	record := func(name, content string) {
		if err := os.WriteFile(filepath.Join(dir, "sauti", name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	record("en/danger.sln16", "audio")
	record("lg/danger.wav", "")
	if err := checkProductionVoice(free, read(t, recorded), dir); err == nil || !strings.Contains(err.Error(), "1 of 2") || !strings.Contains(err.Error(), "sauti/lg/danger") {
		t.Fatalf("an empty recording: %v", err)
	}
	record("lg/danger.wav", "audio")
	// Asterisk's own second of silence, between the groups of a reference.
	if err := checkProductionVoice(free, read(t, recorded), dir); err == nil || !strings.Contains(err.Error(), "core sounds") {
		t.Fatalf("no silence: %v", err)
	}
	for _, under := range []string{"silence", "en/silence"} {
		silence := filepath.Join(dir, under)
		if err := os.MkdirAll(silence, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(silence, "1.sln16"), []byte("audio"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := checkProductionVoice(free, read(t, recorded), dir); err != nil {
			t.Fatalf("silence in %s: %v", under, err)
		}
		if err := os.RemoveAll(silence); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "silence"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "silence", "1.wav"), []byte("audio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkProductionVoice("0800 123 457", read(t, recorded), dir); err == nil || !strings.Contains(err.Error(), "front-door.yaml") {
		t.Fatalf("a caller ID that no text names: %v", err)
	}
	t.Setenv("SAUTI_COORDINATOR_BACKUP_DIAL", "PJSIP/sauti-coordinators-backup-placeholder")
	if err := checkProductionVoice(free, read(t, recorded), dir); err == nil || !strings.Contains(err.Error(), "BACKUP") {
		t.Fatalf("placeholder backup: %v", err)
	}
}

// The catalogue covers the shipped configuration and gazetteer. A decline reason or
// a place that it does not know is refused by name: nobody would hear it.
func TestTheCatalogueCoversWhatIsInForce(t *testing.T) {
	needed := func(change func(*config.Bundle, []byte) []byte) []string {
		t.Helper()
		b, err := config.Load(os.DirFS("../../config"))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile("../../config/gated/gazetteer.yaml")
		if err != nil {
			t.Fatal(err)
		}
		g, err := location.ParseFile(change(&b, raw))
		if err != nil {
			t.Fatal(err)
		}
		m, err := intake.NewMachine(b.Tool1, g, b.Intake.DispatchTriggerScreen)
		if err != nil {
			t.Fatal(err)
		}
		return ivr.Recordings(m.AllPrompts(), b)
	}
	const catalogue = "../../telephony/prompts/catalogue.yaml"
	if err := checkCatalogue(read(t, catalogue), needed(func(_ *config.Bundle, raw []byte) []byte { return raw })); err != nil {
		t.Errorf("the shipped files: %v", err)
	}
	reason := needed(func(b *config.Bundle, raw []byte) []byte {
		b.Responder.DeclineReasons["vht"][0].Code = "flooded_road"
		return raw
	})
	if err := checkCatalogue(read(t, catalogue), reason); err == nil || !strings.Contains(err.Error(), "lacks 2 of") || !strings.Contains(err.Error(), "sauti/en/decline-reason-flooded_road") {
		t.Errorf("a new decline reason: %v", err)
	}
	place := needed(func(_ *config.Bundle, raw []byte) []byte {
		return bytes.ReplaceAll(raw, []byte("w01_market"), []byte("w01_bridge"))
	})
	if err := checkCatalogue(read(t, catalogue), place); err == nil || !strings.Contains(err.Error(), "lacks 2 of") || !strings.Contains(err.Error(), "sauti/en/landmark-w01_bridge") {
		t.Errorf("a new place: %v", err)
	}
	if _, err := readCatalogue(filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Error("a catalogue that is not there")
	}
}

func TestProductionSpeechAssistStaysRefused(t *testing.T) {
	cfg := config.Bundle{}
	cfg.Flags.SpeechAssist = true
	err := refuseProductionSpeech(cfg, "production")
	if err == nil || (!strings.Contains(err.Error(), "SALT") && !strings.Contains(err.Error(), "speech")) {
		t.Fatalf("production speech assist = %v", err)
	}
	cfg.Flags.SpeechAssist = false
	if err := refuseProductionSpeech(cfg, "production"); err != nil {
		t.Fatalf("speech_assist off: %v", err)
	}
}

func read(t *testing.T, path string) promptCatalogue {
	t.Helper()
	cat, err := readCatalogue(path)
	if err != nil {
		t.Fatal(err)
	}
	return cat
}
