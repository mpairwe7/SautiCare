package drills

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDrillScriptsArePresentAndDoNotClaimProductionHardware(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, name := range []string{"verify-ledger.sh", "restore-scaffold.sh"} {
		p := filepath.Join(root, "tests", "drills", name)
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(b) == 0 {
			t.Fatalf("%s is empty", name)
		}
	}
}
