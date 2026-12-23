package location

import "testing"

func TestMatchInWardStaysInsideCallerWard(t *testing.T) {
	f, err := ParseFile([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	got := f.MatchInWard("w01", "Kawempe Market")
	if !got.Found || got.LandmarkID != "w01_l1" {
		t.Fatalf("w01 market = %+v", got)
	}
	other := f.MatchInWard("w02", "Kawempe Market")
	if other.Found {
		t.Fatalf("w02 matched a w01 landmark: %+v", other)
	}
	free := f.MatchInWard("w01", "somewhere invented")
	if free.Found {
		t.Fatalf("free text matched: %+v", free)
	}
}
