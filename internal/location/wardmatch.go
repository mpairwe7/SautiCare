package location

import "strings"

// MatchInWard returns a landmark in wardID whose alias equals the
// normalised transcript or appears in it as a whole phrase. Matching never
// leaves the named ward. An ambiguous tie is not a match, so speech assist
// cannot dispatch free text.
func (f File) MatchInWard(wardID, text string) Match {
	n := Normalise(text)
	if n == "" || wardID == "" {
		return Match{}
	}
	padded := " " + n + " "
	var best Match
	bestLen := 0
	tie := false
	for _, l := range f.Landmarks {
		if l.WardID != wardID {
			continue
		}
		for _, a := range l.Aliases {
			if a == "" {
				continue
			}
			if n != a && !strings.Contains(padded, " "+a+" ") {
				continue
			}
			switch {
			case len(a) > bestLen:
				best = Match{LandmarkID: l.ID, Similarity: 1, Found: true}
				bestLen = len(a)
				tie = false
			case len(a) == bestLen && best.Found && best.LandmarkID != l.ID:
				tie = true
			}
		}
	}
	if tie {
		return Match{}
	}
	return best
}
