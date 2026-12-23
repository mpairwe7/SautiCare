package location

import "testing"

func FuzzMatchInWard(f *testing.F) {
	parsed, err := ParseFile([]byte(sample))
	if err != nil {
		f.Fatal(err)
	}
	f.Add("w01", "Kawempe Market")
	f.Add("w02", "Kawempe Market")
	f.Add("", "")
	f.Fuzz(func(t *testing.T, wardID, text string) {
		got := parsed.MatchInWard(wardID, text)
		if !got.Found {
			return
		}
		if got.LandmarkID == "" {
			t.Fatal("found match with empty landmark id")
		}
		for _, l := range parsed.Landmarks {
			if l.ID == got.LandmarkID && l.WardID != wardID {
				t.Fatalf("matched landmark %s in ward %s for caller ward %s", l.ID, l.WardID, wardID)
			}
		}
	})
}
