package assist

import (
	"fmt"
	"strings"
)

// LandmarkCase is one independent evaluation row. ExpectedLandmark is a
// gazetteer ID. Transcript is synthetic text, never live caller audio.
type LandmarkCase struct {
	WardID           string `yaml:"ward_id"`
	Transcript       string `yaml:"transcript"`
	ExpectedLandmark string `yaml:"expected_landmark"`
}

// LandmarkScore counts exact gazetteer hits. It is not a word-error rate
// and it does not invent a clinical WER number.
type LandmarkScore struct {
	Cases  int
	Hits   int
	Misses int
	Keypad int
}

// Matcher is the ward-bounded gazetteer match speech assist already uses.
type LandmarkMatcher interface {
	Match(wardID, transcript string) Place
}

// ScoreLandmarks scores synthetic transcripts against expected gazetteer
// IDs. An unmatched or ambiguous transcript counts as a miss and a keypad
// fallback. speech_assist stays unused here: this harness never opens live
// capture.
func ScoreLandmarks(m LandmarkMatcher, cases []LandmarkCase) (LandmarkScore, error) {
	if m == nil {
		return LandmarkScore{}, fmt.Errorf("assist: a matcher is required")
	}
	var s LandmarkScore
	for _, c := range cases {
		if strings.TrimSpace(c.WardID) == "" || strings.TrimSpace(c.ExpectedLandmark) == "" {
			return LandmarkScore{}, fmt.Errorf("assist: ward and expected landmark are required")
		}
		s.Cases++
		got := m.Match(c.WardID, c.Transcript)
		if got.Found && got.LandmarkID == c.ExpectedLandmark {
			s.Hits++
			continue
		}
		s.Misses++
		s.Keypad++
	}
	return s, nil
}
