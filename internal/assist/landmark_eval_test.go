package assist

import "testing"

func TestScoreLandmarksCountsHitsMissesAndKeypad(t *testing.T) {
	m := wardStub{places: map[string]Place{
		"w01|Market": {LandmarkID: "w01_market", Name: "Market", Found: true},
	}}
	got, err := ScoreLandmarks(m, []LandmarkCase{
		{WardID: "w01", Transcript: "Market", ExpectedLandmark: "w01_market"},
		{WardID: "w01", Transcript: "unknown place", ExpectedLandmark: "w01_market"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Cases != 2 || got.Hits != 1 || got.Misses != 1 || got.Keypad != 1 {
		t.Fatalf("score = %+v", got)
	}
}

func TestScoreLandmarksRequiresAMatcher(t *testing.T) {
	if _, err := ScoreLandmarks(nil, nil); err == nil {
		t.Fatal("nil matcher accepted")
	}
}
