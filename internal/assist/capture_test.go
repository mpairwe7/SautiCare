package assist

import (
	"errors"
	"testing"
)

func TestSyntheticCaptureAllowedWhenFlagOff(t *testing.T) {
	if err := AllowCapture(SourceSynthetic, false, false); err != nil {
		t.Fatal(err)
	}
}

func TestLiveCaptureRefusedWhenFlagOff(t *testing.T) {
	if err := AllowCapture(SourceLive, false, true); !errors.Is(err, ErrLiveCapture) {
		t.Fatalf("flag off live = %v", err)
	}
}

func TestLiveCaptureRefusedWithoutEthics(t *testing.T) {
	if err := AllowCapture(SourceLive, true, false); !errors.Is(err, ErrLiveCapture) {
		t.Fatalf("no ethics = %v", err)
	}
	if LiveCaptureAllowed(true) {
		t.Fatal("EthicsAmendment must stay false in this revision")
	}
	if LiveCaptureAllowed(false) {
		t.Fatal("flag off allowed live capture")
	}
}
