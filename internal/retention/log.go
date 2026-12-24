package retention

import (
	"fmt"
	"os"
	"strings"
	"time"
)

// AppendLog writes coded destruction-log rows. It never writes personal data.
// Production crypto-shredding must not call this without OpenBao.
func AppendLog(path string, entries []LogEntry) (err error) {
	if strings.TrimSpace(path) == "" {
		return fmt.Errorf("retention: destruction log path is required")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}()
	for _, e := range entries {
		if strings.TrimSpace(e.ID) == "" {
			return fmt.Errorf("retention: destruction log id is required")
		}
		when := e.Destroyed.UTC()
		if when.IsZero() {
			when = time.Now().UTC()
		}
		if _, err := fmt.Fprintf(f, "%s\t%s\t%s\n", when.Format(time.RFC3339), e.ID, e.Reason); err != nil {
			return err
		}
	}
	return nil
}
