package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"sautihealth.com/sauti/internal/audit"
	"sautihealth.com/sauti/internal/platform/metrics"
)

func scrape(t *testing.T, reg *metrics.Registry) string {
	t.Helper()
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}

// Once an operator restores the witnessed history and a checkpoint signs
// again, the divergence alarm clears (CodeRabbit PR #4); an unrelated
// failure leaves it as it was.
func TestSuccessfulCheckpointClearsTheDivergenceGauge(t *testing.T) {
	reg := metrics.NewRegistry()
	m := newRelayMetrics(reg)
	log := slog.New(slog.NewTextHandler(io.Discard, nil))

	m.checkpointed(log, audit.Checkpoint{}, fmt.Errorf("checkpoint: %w", audit.ErrChainDiverged))
	if got := scrape(t, reg); !strings.Contains(got, "\nsauti_audit_chain_diverged 1\n") {
		t.Fatalf("after divergence:\n%s", got)
	}
	m.checkpointed(log, audit.Checkpoint{}, errors.New("checkpoint: head: connection refused"))
	if got := scrape(t, reg); !strings.Contains(got, "\nsauti_audit_chain_diverged 1\n") {
		t.Fatalf("an I/O failure cleared the divergence alarm:\n%s", got)
	}
	m.checkpointed(log, audit.Checkpoint{Seq: 9}, nil)
	got := scrape(t, reg)
	if !strings.Contains(got, "\nsauti_audit_chain_diverged 0\n") || !strings.Contains(got, "\nsauti_audit_checkpoints_total 1\n") {
		t.Fatalf("after a successful checkpoint:\n%s", got)
	}
}

// ADR-0068: a poison row holds the relay, not the process. The gauge that pages
// stays up for Prometheus to read, the row is tried again, and the relay goes
// on by itself once the row is corrected. Any other end of the relay ends the
// term as before.
func TestAPoisonRowHoldsTheRelayUntilItIsCorrected(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := metrics.NewRegistry()
		m := newRelayMetrics(reg)
		halted := func() float64 { v, _ := reg.Value("sauti_outbox_halted"); return v }
		var corrected atomic.Bool
		broken := errors.New("lost the lock")
		done := make(chan error, 1)
		go func() {
			done <- m.relayPastPoison(t.Context(), slog.New(slog.DiscardHandler), time.Minute, func(context.Context) error {
				if !corrected.Load() {
					m.Poison()
					return fmt.Errorf("relay: %w", audit.ErrPoisonRow)
				}
				m.Relayed(1)
				time.Sleep(time.Minute) // the relay goes on within its term
				return broken
			})
		}()
		time.Sleep(time.Hour)
		synctest.Wait()
		if len(done) != 0 || halted() != 1 {
			t.Fatalf("after an hour on a poison row: ended %v, halted %v", len(done) == 1, halted())
		}
		corrected.Store(true)
		time.Sleep(time.Minute + time.Second)
		if len(done) != 0 || halted() != 0 {
			t.Fatalf("a relay that runs again: ended %v, halted %v", len(done) == 1, halted())
		}
		if err := <-done; !errors.Is(err, broken) || halted() != 0 {
			t.Fatalf("after the correction: %v, halted %v", err, halted())
		}
	})
	// A term that ends on the poison row leaves the page to the next leader.
	reg := metrics.NewRegistry()
	m := newRelayMetrics(reg)
	ctx, cancel := context.WithCancel(t.Context())
	err := m.relayPastPoison(ctx, slog.New(slog.DiscardHandler), time.Hour, func(context.Context) error {
		m.Lag(time.Hour)
		m.Poison()
		cancel()
		return audit.ErrPoisonRow
	})
	halted, _ := reg.Value("sauti_outbox_halted")
	if lag, _ := reg.Value("sauti_outbox_lag_seconds"); !errors.Is(err, context.Canceled) || halted != 0 || lag != 0 {
		t.Fatalf("a term that ended: %v, halted %v, a lag of %v s; want neither", err, halted, lag)
	}
}

// partitions is a store whose event partitions a test sets.
type partitions struct{ atomic.Pointer[partitionState] }

type partitionState struct {
	rows  int64
	ahead int
	err   error
}

func (p *partitions) DefaultPartitionRows(context.Context) (int64, error) {
	s := p.Load()
	return s.rows, s.err
}

func (p *partitions) EventPartitionsAhead(context.Context) (int, error) {
	s := p.Load()
	return s.ahead, s.err
}

// An instance that no longer leads reports nothing about the ledger or the
// partitions. Its last values would keep an alert up beside a healthy leader.
func TestAnOldLeaderTakesItsGaugesDown(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := metrics.NewRegistry()
		m := newRelayMetrics(reg)
		log := slog.New(slog.DiscardHandler)
		want := func(when string, diverged, rows, ahead float64) {
			t.Helper()
			synctest.Wait()
			for name, want := range map[string]float64{"sauti_audit_chain_diverged": diverged, "sauti_event_default_partition_rows": rows, "sauti_event_partitions_ahead": ahead} {
				if got, _ := reg.Value(name); got != want {
					t.Errorf("%s: %s is %v, want %v", when, name, got, want)
				}
			}
		}
		var store partitions
		store.Store(&partitionState{ahead: 3})
		ctx, cancel := context.WithCancel(t.Context())
		go m.checkpointEvery(ctx, log, 5*time.Minute, func(context.Context) (audit.Checkpoint, error) {
			return audit.Checkpoint{}, audit.ErrChainDiverged
		})
		go m.watchPartitions(ctx, log, 5*time.Minute, &store)
		want("at the start of the term", 0, 0, 3)
		store.Store(&partitionState{rows: 7, ahead: 1})
		time.Sleep(5*time.Minute + time.Second)
		want("while it leads", 1, 7, 1)
		store.Store(&partitionState{err: errors.New("connection refused")})
		time.Sleep(5 * time.Minute)
		want("while the store cannot be read", 1, 7, 0)
		cancel()
		want("after the term", 0, 0, 0)
	})
}

// One process can lead twice in a row. A watcher of the first term that was still
// reading when the term ended must not clear what the second term has set.
func TestATermEndsWithItsWorkers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := metrics.NewRegistry()
		m := newRelayMetrics(reg)
		log := slog.New(slog.DiscardHandler)
		ctx, end := context.WithCancel(t.Context())
		slow := slowPartitions{time.Minute}
		first := make(chan error, 1)
		untilEnd := func(c context.Context) error { <-c.Done(); return c.Err() }
		go func() {
			first <- during(ctx, untilEnd, func(c context.Context) { m.watchPartitions(c, log, 5*time.Minute, slow) })
		}()
		synctest.Wait()
		end()
		if err := <-first; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		ctx, end = context.WithCancel(t.Context())
		defer end()
		var store partitions
		store.Store(&partitionState{ahead: 3})
		go during(ctx, untilEnd, func(c context.Context) { m.watchPartitions(c, log, 5*time.Minute, &store) })
		time.Sleep(2 * time.Minute) // longer than the read that the first term left
		if ahead, _ := reg.Value("sauti_event_partitions_ahead"); ahead != 3 {
			t.Errorf("%v months ahead in the second term, want 3", ahead)
		}
	})
}

// slowPartitions answers after a time, also when nobody waits any longer.
type slowPartitions struct{ after time.Duration }

func (s slowPartitions) DefaultPartitionRows(context.Context) (int64, error) {
	time.Sleep(s.after)
	return 0, nil
}

func (s slowPartitions) EventPartitionsAhead(context.Context) (int, error) { return 3, nil }

// F-17: a deployment that still names the relay's address SAUTI_HTTP_ADDR keeps
// it, with a warning; the one name every process uses wins when both are set.
func TestTheRelayStillReadsItsOldAddressVariable(t *testing.T) {
	for name, tc := range map[string]struct {
		admin, old, want string
		warned           bool
	}{
		"neither": {"", "", "127.0.0.1:9103", false},
		"new":     {"127.0.0.1:1", "", "127.0.0.1:1", false},
		"old":     {"", "127.0.0.1:2", "127.0.0.1:2", true},
		"both":    {"127.0.0.1:1", "127.0.0.1:2", "127.0.0.1:1", false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("SAUTI_ADMIN_ADDR", tc.admin)
			t.Setenv("SAUTI_HTTP_ADDR", tc.old)
			var logs strings.Builder
			if got := adminAddr(slog.New(slog.NewTextHandler(&logs, nil))); got != tc.want {
				t.Fatalf("address %q, want %q", got, tc.want)
			}
			if warned := strings.Contains(logs.String(), "SAUTI_HTTP_ADDR is deprecated"); warned != tc.warned {
				t.Fatalf("warned %v, want %v: %s", warned, tc.warned, logs.String())
			}
		})
	}
}

// F-21: at the start, and not when the relay takes over.
func TestTheRelayDoesNotStartWithAValueItCannotRunWith(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("../../config")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "platform.yaml"), []byte("outbox_batch_size: 100\nrelay_poll_interval: 1s\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SAUTI_ENV", "dev")
	t.Setenv("SAUTI_CONFIG_DIR", dir)
	t.Setenv("SAUTI_OP_DSN", "")
	if err := run(slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), "checkpoint_interval") {
		t.Fatalf("started: %v", err)
	}
}

func TestOutboxRelayProductionRefusesPendingProtocol(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	t.Setenv("SAUTI_CONFIG_DIR", "../../config")
	t.Setenv("SAUTI_OP_DSN", "")
	t.Setenv("SAUTI_AUDIT_DSN", "")
	err := run(slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), "protocol_status") {
		t.Fatalf("expected pending protocol refusal, got %v", err)
	}
}
