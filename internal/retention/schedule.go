// Package retention applies the retention schedule in lab mode: holds,
// destruction eligibility and a coded destruction log. Production refuses
// crypto-shredding without OpenBao and the DPO control group (ADR-0057).
package retention

import (
	"fmt"
	"time"
)

// Item is a coded retention candidate. It holds no personal data.
type Item struct {
	ID        string
	Hold      bool
	DestroyBy time.Time
	Destroyed bool
}

// LogEntry is one lab destruction-log row. It names the coded ID only.
type LogEntry struct {
	ID        string
	Destroyed time.Time
	Reason    string
}

// Due reports whether an unheld item has reached its destruction deadline.
func Due(item Item, now time.Time) bool {
	return !item.Hold && !item.Destroyed && !item.DestroyBy.IsZero() && !now.Before(item.DestroyBy)
}

// Destroy marks a due item destroyed. A hold refuses destruction.
func Destroy(item Item, now time.Time) (Item, error) {
	if item.Hold {
		return item, fmt.Errorf("retention: %s is on hold", item.ID)
	}
	if !Due(item, now) {
		return item, fmt.Errorf("retention: %s is not due", item.ID)
	}
	item.Destroyed = true
	return item, nil
}

// Apply evaluates a schedule: held items stay, due items are marked
// destroyed, and each destruction is appended to the log. Production must
// not call this for live crypto-shredding.
func Apply(items []Item, now time.Time) ([]Item, []LogEntry, error) {
	out := make([]Item, 0, len(items))
	var log []LogEntry
	for _, item := range items {
		if item.Hold || item.Destroyed || !Due(item, now) {
			out = append(out, item)
			continue
		}
		got, err := Destroy(item, now)
		if err != nil {
			return nil, nil, err
		}
		out = append(out, got)
		log = append(log, LogEntry{ID: got.ID, Destroyed: now.UTC(), Reason: "schedule_due"})
	}
	return out, log, nil
}
