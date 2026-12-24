package retention

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHoldBlocksDestruction(t *testing.T) {
	now := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	held := Item{ID: "k1", Hold: true, DestroyBy: now.Add(-time.Hour)}
	if Due(held, now) {
		t.Fatal("held item reported due")
	}
	if _, err := Destroy(held, now); err == nil {
		t.Fatal("held item destroyed")
	}
	due := Item{ID: "k2", DestroyBy: now.Add(-time.Minute)}
	got, err := Destroy(due, now)
	if err != nil || !got.Destroyed {
		t.Fatalf("due destroy: %+v %v", got, err)
	}
}

func TestApplyWritesACodedDestructionLog(t *testing.T) {
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	items := []Item{
		{ID: "held", Hold: true, DestroyBy: now.Add(-time.Hour)},
		{ID: "due", DestroyBy: now.Add(-time.Minute)},
		{ID: "later", DestroyBy: now.Add(time.Hour)},
	}
	got, log, err := Apply(items, now)
	if err != nil {
		t.Fatal(err)
	}
	if !got[1].Destroyed || got[0].Destroyed || got[2].Destroyed {
		t.Fatalf("apply = %+v", got)
	}
	if len(log) != 1 || log[0].ID != "due" {
		t.Fatalf("log = %+v", log)
	}
	path := filepath.Join(t.TempDir(), "destruction.log")
	if err := AppendLog(path, log); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil || len(b) == 0 {
		t.Fatalf("destruction log %q %v", b, err)
	}
}
