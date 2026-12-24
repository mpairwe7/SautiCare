package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckProductionVoice(t *testing.T) {
	t.Setenv("SAUTI_ARI_DIAL", "")
	t.Setenv("SAUTI_ARI_CALLER_ID", "")
	t.Setenv("SAUTI_COORDINATOR_DIAL", "")
	t.Setenv("SAUTI_COORDINATOR_BACKUP_DIAL", "")
	dir := t.TempDir()
	placeholder := filepath.Join(dir, "placeholder.yaml")
	if err := os.WriteFile(placeholder, []byte("status: placeholder\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkProductionVoice(placeholder); err == nil || !strings.Contains(err.Error(), "SAUTI_ARI_DIAL") {
		t.Fatalf("missing dial: %v", err)
	}
	t.Setenv("SAUTI_ARI_DIAL", "PJSIP/{number}@sauti-trunk")
	t.Setenv("SAUTI_ARI_CALLER_ID", "0800123456")
	t.Setenv("SAUTI_COORDINATOR_DIAL", "PJSIP/sauti-coordinators")
	t.Setenv("SAUTI_COORDINATOR_BACKUP_DIAL", "PJSIP/sauti-coordinators-backup")
	if err := checkProductionVoice(placeholder); err == nil || !strings.Contains(err.Error(), "recorded prompts") {
		t.Fatalf("placeholder catalogue: %v", err)
	}
	recorded := filepath.Join(dir, "recorded.yaml")
	if err := os.WriteFile(recorded, []byte("status: recorded\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := checkProductionVoice(recorded); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAUTI_COORDINATOR_BACKUP_DIAL", "PJSIP/sauti-coordinators-backup-placeholder")
	if err := checkProductionVoice(recorded); err == nil || !strings.Contains(err.Error(), "BACKUP") {
		t.Fatalf("placeholder backup: %v", err)
	}
}
