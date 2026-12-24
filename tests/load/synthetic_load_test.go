// Package load holds local synthetic load scaffolding. These tests do not
// claim a drill ran on production hardware.
package load

import "testing"

func TestSyntheticSessionAndIncidentBudget(t *testing.T) {
	const sessions, incidents = 200, 50
	if sessions != 200 || incidents != 50 {
		t.Fatalf("M7 load budget drifted: sessions=%d incidents=%d", sessions, incidents)
	}
	// The budget is the M7 target. This unit check keeps the numbers named
	// in the repository; the k6 scripts against simulators remain the load
	// run, and production hardware is out of scope here.
}
