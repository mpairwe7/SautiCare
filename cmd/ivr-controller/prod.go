package main

import (
	"fmt"
	"os"
	"strings"

	"go.yaml.in/yaml/v4"
)

type promptCatalogue struct {
	Status string `yaml:"status"`
}

func placeholderDial(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	return s == "" || strings.Contains(s, "placeholder") || strings.Contains(s, "pending")
}

// checkProductionVoice refuses a production voice line that cannot ring a
// coordinator, present Sauti's caller ID, dial the trunk, or play recorded
// prompts. Lab and development keep the start-up warnings (UX-7, F-62).
func checkProductionVoice(cataloguePath string) error {
	for _, key := range []string{
		"SAUTI_ARI_DIAL",
		"SAUTI_ARI_CALLER_ID",
		"SAUTI_COORDINATOR_DIAL",
		"SAUTI_COORDINATOR_BACKUP_DIAL",
	} {
		if placeholderDial(os.Getenv(key)) {
			return fmt.Errorf("ivr-controller: production requires a non-placeholder %s", key)
		}
	}
	b, err := os.ReadFile(cataloguePath)
	if err != nil {
		return fmt.Errorf("ivr-controller: production prompt catalogue: %w", err)
	}
	var cat promptCatalogue
	if err := yaml.Unmarshal(b, &cat); err != nil {
		return fmt.Errorf("ivr-controller: production prompt catalogue: %w", err)
	}
	if strings.TrimSpace(cat.Status) != "recorded" {
		return fmt.Errorf("ivr-controller: production requires recorded prompts, catalogue status is %q", cat.Status)
	}
	return nil
}
