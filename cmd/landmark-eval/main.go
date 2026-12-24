// Command landmark-eval scores synthetic transcripts against expected
// gazetteer landmark IDs. It is an independent evaluation harness. It does
// not compute or invent a word-error rate, does not enable speech_assist,
// and refuses production.
package main

import (
	"fmt"
	"os"
	"strings"

	"go.yaml.in/yaml/v4"

	"sautihealth.com/sauti/internal/assist"
	"sautihealth.com/sauti/internal/location"
)

type caseFile struct {
	Cases []assist.LandmarkCase `yaml:"cases"`
}

type matcher struct{ gaz location.File }

func (m matcher) Match(wardID, transcript string) assist.Place {
	hit := m.gaz.MatchInWard(wardID, transcript)
	if !hit.Found {
		return assist.Place{}
	}
	name := hit.LandmarkID
	if l, ok := m.gaz.Landmark(hit.LandmarkID); ok {
		name = l.Name.EN
	}
	return assist.Place{LandmarkID: hit.LandmarkID, Name: name, Found: true}
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	if os.Getenv("SAUTI_ENV") == "production" {
		return fmt.Errorf("landmark-eval: development/testing only; production SALT serving stays undeployed")
	}
	casesPath := "tests/eval/landmarks.yaml"
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		casesPath = os.Args[1]
	}
	raw, err := os.ReadFile(casesPath)
	if err != nil {
		return err
	}
	var cf caseFile
	if err := yaml.Unmarshal(raw, &cf); err != nil {
		return err
	}
	gazRaw, err := os.ReadFile("config/gated/gazetteer.yaml")
	if err != nil {
		return err
	}
	gaz, err := location.ParseFile(gazRaw)
	if err != nil {
		return err
	}
	score, err := assist.ScoreLandmarks(matcher{gaz}, cf.Cases)
	if err != nil {
		return err
	}
	fmt.Printf("cases=%d hits=%d misses=%d keypad=%d\n", score.Cases, score.Hits, score.Misses, score.Keypad)
	fmt.Println("independent landmark accuracy harness; not a clinical WER; speech_assist stays false")
	fmt.Println("production identity remains Sunbird asr-whisper-large-v3-salt @ 0f597078d4a057f164403aac9e79943703013346")
	return nil
}
