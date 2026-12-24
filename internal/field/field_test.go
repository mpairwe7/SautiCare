package field

import (
	"testing"
	"time"

	"sautihealth.com/sauti/internal/location"
)

func TestNextStatusByRole(t *testing.T) {
	if got := Next("vht", nil); got != Arrived {
		t.Fatalf("vht next = %s", got)
	}
	if got := Next("vht", []Status{Arrived}); got != "" {
		t.Fatalf("vht after arrival = %s", got)
	}
	if got := Next("transporter", []Status{Arrived}); got != Departed {
		t.Fatalf("transporter after arrival = %s", got)
	}
	if err := Allowed("transporter", nil, Departed); err == nil {
		t.Fatal("departed before arrived accepted")
	}
}

func TestImplausibleBounds(t *testing.T) {
	t0 := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	from := location.Cell{Col: 0, Row: 0}
	to := location.Cell{Col: 2, Row: 0}
	min := 60 * time.Second
	if Implausible(t0, t0.Add(2*min), &from, &to, min) {
		t.Fatal("arrival exactly at the bound flagged")
	}
	if !Implausible(t0, t0.Add(2*min-time.Second), &from, &to, min) {
		t.Fatal("arrival under the bound not flagged")
	}
	if Implausible(t0, t0.Add(time.Second), &from, &from, min) {
		t.Fatal("distance 0 flagged")
	}
	if Implausible(t0, t0.Add(time.Second), nil, &to, min) {
		t.Fatal("unplaced responder flagged")
	}
}

func TestPendingTool2CodesArePlaceholders(t *testing.T) {
	for _, c := range PendingTool2() {
		if c.Label != "PENDING-TOOL2" {
			t.Fatalf("invented Tool 2 label %q", c.Label)
		}
		if !ValidPendingTool2(c.Code) {
			t.Fatalf("pending code %s rejected", c.Code)
		}
	}
	if ValidPendingTool2("tourniquet") {
		t.Fatal("invented clinical Tool 2 code accepted")
	}
}
