package config

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Field is gated/field.yaml: verification timers and plausibility bounds.
type Field struct {
	Status             string   `yaml:"status"`
	Version            string   `yaml:"version"`
	SilentAfter        Duration `yaml:"silent_after"`
	CallerPollInterval Duration `yaml:"caller_poll_interval"`
	CallerPollUntil    Duration `yaml:"caller_poll_until"`
	AnswerTimeout      Duration `yaml:"answer_timeout"`
	ArrivalCallRetry   Duration `yaml:"arrival_call_retry"`
	ConfirmationWindow Duration `yaml:"confirmation_window"`
	Plausibility       struct {
		MinPerZone Duration `yaml:"min_per_zone"`
	} `yaml:"plausibility"`
	Variance struct {
		Window       int     `yaml:"window"`
		MinIntervals int     `yaml:"min_intervals"`
		MaxCV        float64 `yaml:"max_cv"`
	} `yaml:"variance"`
}

// Tool2 is gated/tool2.yaml: pending Tool 2 codes only.
type Tool2 struct {
	Status    string        `yaml:"status"`
	Languages []string      `yaml:"languages"`
	Prompt    Text          `yaml:"prompt"`
	Outcomes  []Tool2Option `yaml:"outcomes"`
	Actions   []Tool2Option `yaml:"actions"`
}

// Tool2Option is one closed code. Labels stay placeholders until Tool 2 arrives.
type Tool2Option struct {
	Code  string `yaml:"code"`
	Label Text   `yaml:"label"`
}

func (f Field) Validate() error {
	if f.Status != "placeholder" && f.Status != "approved" {
		return fmt.Errorf("field: status %q", f.Status)
	}
	if f.Version == "" {
		return errors.New("field: version is required")
	}
	if f.Plausibility.MinPerZone.Duration <= 0 {
		return errors.New("field: plausibility.min_per_zone must be positive")
	}
	if f.SilentAfter.Duration <= 0 || f.AnswerTimeout.Duration <= 0 {
		return errors.New("field: silent_after and answer_timeout must be positive")
	}
	return nil
}

func (t Tool2) Validate() error {
	if t.Status != "placeholder" && t.Status != "approved" {
		return fmt.Errorf("tool2: status %q", t.Status)
	}
	if len(t.Outcomes) == 0 || len(t.Actions) == 0 {
		return errors.New("tool2: outcomes and actions are required")
	}
	for _, lang := range []string{"en", "lg"} {
		if strings.TrimSpace(t.Prompt[lang]) == "" {
			return fmt.Errorf("tool2: prompt/%s is missing", lang)
		}
	}
	for _, group := range [][]Tool2Option{t.Outcomes, t.Actions} {
		for _, o := range group {
			if o.Code == "" || (t.Status == "placeholder" && !strings.HasPrefix(o.Code, "pending_tool2_")) {
				return fmt.Errorf("tool2: placeholder code %q must stay pending_tool2_*", o.Code)
			}
		}
	}
	return nil
}

func (t Tool2) texts() [][3]string {
	var out [][3]string
	for _, lang := range t.Languages {
		out = append(out, [3]string{"tool2.prompt", lang, t.Prompt[lang]})
	}
	for _, o := range append(append([]Tool2Option{}, t.Outcomes...), t.Actions...) {
		for _, lang := range t.Languages {
			out = append(out, [3]string{"tool2." + o.Code, lang, o.Label[lang]})
		}
	}
	return out
}

// MinPerZone is the lower plausibility bound.
func (f Field) MinPerZone() time.Duration { return f.Plausibility.MinPerZone.Duration }
