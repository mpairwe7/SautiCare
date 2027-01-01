// Command outbox-relay is the only process with audit-store credentials. It
// relays the operational outbox into the hash-chained audit ledger, at least
// once and in order, and signs a checkpoint of the chain head on a fixed
// interval (spec §6.3, ADR-0004, ADR-0005). Exactly one instance is active
// at a time (advisory-lock leadership); standbys stay live and take over.
//
// Environment:
//
//	SAUTI_ENV          dev | test | production
//	SAUTI_OP_DSN       operational store, role op_relay
//	SAUTI_AUDIT_DSN    audit store, role audit_appender
//	SAUTI_DEVKEYS_DIR  development key directory (refused in production)
//	SAUTI_WITNESS_DIR  write-once checkpoint witness directory
//	SAUTI_CONFIG_DIR   configuration directory (config/)
//	SAUTI_ADMIN_ADDR   health and metrics (default 127.0.0.1:9103)
//	SAUTI_ORIGIN       ledger origin name (default sauti-dispatch)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"sautihealth.com/sauti/internal/audit"
	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/platform/devkeys"
	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/health"
	"sautihealth.com/sauti/internal/platform/lifecycle"
	"sautihealth.com/sauti/internal/platform/logging"
	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/auditstore"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
)

const leaderKey = 7347002

// partitionMonthsAhead is how far ahead the leader keeps monthly
// incident_events partitions.
const partitionMonthsAhead = 3

// partitionWatch is how often the leader looks at the partitions.
const partitionWatch = 5 * time.Minute

type relayMetrics struct {
	relayed  *metrics.Counter
	lag      *metrics.Gauge
	poison   *metrics.Counter
	checkpts *metrics.Counter
	diverged *metrics.Gauge
	leader   *metrics.Gauge
	halted   *metrics.Gauge
	stray    *metrics.Gauge
	ahead    *metrics.Gauge
}

func newRelayMetrics(reg *metrics.Registry) relayMetrics {
	return relayMetrics{
		relayed:  reg.Counter("sauti_outbox_relayed_total", "Outbox rows delivered to the audit ledger."),
		lag:      reg.Gauge("sauti_outbox_lag_seconds", "Age of the oldest undelivered audit outbox row."),
		poison:   reg.Counter("sauti_outbox_poison_total", "Outbox rows that violated the audit payload contract."),
		checkpts: reg.Counter("sauti_audit_checkpoints_total", "Signed audit checkpoints written."),
		diverged: reg.Gauge("sauti_audit_chain_diverged", "1 when the ledger no longer matches the last witnessed checkpoint."),
		leader:   reg.Gauge("sauti_outbox_leader", "1 while this instance holds the relay leader lock."),
		halted:   reg.Gauge("sauti_outbox_halted", "1 while a poison row holds the audit relay."),
		stray:    reg.Gauge("sauti_event_default_partition_rows", "Events in the DEFAULT partition, as the leader last read them."),
		ahead:    reg.Gauge("sauti_event_partitions_ahead", "Coming months that have their event partition, up to the first that has none; 0 when the leader cannot read them, and on a standby."),
	}
}

func (m relayMetrics) Relayed(n int) {
	m.halted.Set(0) // the row that held the relay has been corrected
	m.relayed.Add(float64(n))
}
func (m relayMetrics) Lag(d time.Duration) { m.lag.Set(d.Seconds()) }
func (m relayMetrics) Poison() {
	m.halted.Set(1)
	m.poison.Add(1)
}

// checkpointed records the outcome of one checkpoint attempt.
func (m relayMetrics) checkpointed(log *slog.Logger, c audit.Checkpoint, err error) {
	switch {
	case errors.Is(err, audit.ErrChainDiverged):
		m.diverged.Set(1)
		log.Error("AUDIT LEDGER DIVERGED from the witnessed checkpoint; refusing to sign (runbook: docs/runbooks/audit-ledger-verification-failure.md)", "err", err)
	case err != nil:
		log.Error("audit checkpoint failed", "err", err)
	default:
		m.diverged.Set(0) // the witnessed history holds again
		m.checkpts.Add(1)
		log.Info("audit checkpoint signed", "seq", c.Seq)
	}
}

// Each loop below runs for one leadership term and is the only one that sets its
// gauges in it, so it is also the one that sets them back when the term ends: an
// old leader must not go on reporting beside a healthy new one.

// checkpointEvery signs a checkpoint at each interval until the term ends.
func (m relayMetrics) checkpointEvery(ctx context.Context, log *slog.Logger, every time.Duration, sign func(context.Context) (audit.Checkpoint, error)) {
	defer m.diverged.Set(0)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c, err := sign(ctx)
			m.checkpointed(log, c, err)
		}
	}
}

// during runs do for one leadership term with the workers beside it, and returns
// when all of them have ended. A worker that outlived its term would set back a
// gauge that the next term has already set.
func during(ctx context.Context, do func(context.Context) error, workers ...func(context.Context)) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer wg.Wait()
	defer cancel()
	for _, w := range workers {
		wg.Go(func() { w(ctx) })
	}
	return do(ctx)
}

// partitionStore is what watchPartitions reads.
type partitionStore interface {
	DefaultPartitionRows(ctx context.Context) (int64, error)
	EventPartitionsAhead(ctx context.Context) (int, error)
}

// watchPartitions exports the state of the event partitions, at once and then at
// each interval, until the term ends. What it cannot read counts as no month
// ahead, so that the alert also covers a watch that is blind.
func (m relayMetrics) watchPartitions(ctx context.Context, log *slog.Logger, every time.Duration, s partitionStore) {
	defer func() {
		m.stray.Set(0)
		m.ahead.Set(0)
	}()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		stray, err := s.DefaultPartitionRows(ctx)
		ahead, aerr := s.EventPartitionsAhead(ctx)
		if err := errors.Join(err, aerr); err != nil {
			m.ahead.Set(0)
			if ctx.Err() == nil {
				log.Warn("the event partitions cannot be read (runbook: docs/runbooks/event-partition-maintenance.md)", "err", err)
			}
		} else {
			m.stray.Set(float64(stray))
			m.ahead.Set(float64(ahead))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func main() {
	log := logging.Setup(os.Stderr)
	if err := run(log); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("outbox-relay stopped", "err", err)
		os.Exit(1)
	}
}

// adminAddr is where health and metrics are served. SAUTI_HTTP_ADDR named it
// until F-17, and names a public listener in every other process: a deployment
// that still sets only that one keeps its address, and is told.
func adminAddr(log *slog.Logger) string {
	if old := env.Default("SAUTI_HTTP_ADDR", ""); old != "" && env.Default("SAUTI_ADMIN_ADDR", "") == "" {
		log.Warn("SAUTI_HTTP_ADDR is deprecated for outbox-relay: set SAUTI_ADMIN_ADDR", "addr", old)
		return old
	}
	return env.Default("SAUTI_ADMIN_ADDR", "127.0.0.1:9103")
}

func run(log *slog.Logger) error {
	ctx, stop, release := lifecycle.Signals()
	defer release()

	senv, err := env.Environment()
	if err != nil {
		return err
	}
	cfg, err := config.Load(os.DirFS(env.Default("SAUTI_CONFIG_DIR", "config")))
	if err != nil {
		return err
	}
	if err := cfg.Platform.Validate(); err != nil {
		return err
	}
	if senv == "production" {
		if err := cfg.ProductionReady(); err != nil {
			return err
		}
		opDSN, err := env.Required("SAUTI_OP_DSN")
		if err != nil {
			return err
		}
		auditDSN, err := env.Required("SAUTI_AUDIT_DSN")
		if err != nil {
			return err
		}
		if err := pg.RequireVerifiedTLS(opDSN); err != nil {
			return err
		}
		if err := pg.RequireVerifiedTLS(auditDSN); err != nil {
			return err
		}
		return errors.New("outbox-relay: production key provider (OpenBao) arrives in P0; refusing to start")
	}
	opDSN, err := env.Required("SAUTI_OP_DSN")
	if err != nil {
		return err
	}
	auditDSN, err := env.Required("SAUTI_AUDIT_DSN")
	if err != nil {
		return err
	}
	keys, err := devkeys.Open(env.Default("SAUTI_DEVKEYS_DIR", ".devkeys"), senv)
	if err != nil {
		return err
	}
	opPool, err := pg.Connect(ctx, opDSN, "outbox-relay", 4)
	if err != nil {
		return err
	}
	defer lifecycle.Close(opPool.Close)
	auditPool, err := pg.Connect(ctx, auditDSN, "outbox-relay", 4)
	if err != nil {
		return err
	}
	defer lifecycle.Close(auditPool.Close)

	reg := metrics.NewRegistry()
	pg.ExportPool(reg, opPool)
	m := newRelayMetrics(reg)
	ledger := auditstore.New(auditPool)
	ops := opstore.New(opPool)
	relay := audit.NewRelay(ops, ledger, log, m, cfg.Platform.OutboxBatchSize)
	witness := devkeys.NewFSWitness(env.Default("SAUTI_WITNESS_DIR", "var/witness"))
	origin := env.Default("SAUTI_ORIGIN", "sauti-dispatch")
	// Fail fast, even as a standby, on a witness store that does not verify.
	// The anchor itself is read again at each leadership term.
	if _, _, err := audit.NewAnchoredCheckpointer(ledger, keys.Signer(), witness, origin, time.Now); err != nil {
		return fmt.Errorf("outbox-relay: witness store failed verification; refusing to start (runbook: docs/runbooks/audit-ledger-verification-failure.md): %w", err)
	}

	mux := http.NewServeMux()
	mux.Handle("/livez", health.Handler(map[string]health.Check{}, nil))
	// Readiness: the operational store only. An audit outage must not take
	// the relay out of rotation; the outbox simply grows (rule 3.14).
	mux.Handle("/readyz", health.Handler(nil, map[string]health.Check{"operational_db": opPool.Ping}))
	mux.Handle("/metrics", reg.Handler())
	srv := health.AdminServer(adminAddr(log), mux)
	adminErr := make(chan error, 1)
	go func() { adminErr <- srv.ListenAndServe() }()

	term := func(lctx context.Context) error {
		m.leader.Set(1)
		defer m.leader.Set(0)
		log.Info("outbox-relay is the active leader")
		// Anchor on the last witnessed checkpoint so the relay never signs a
		// head whose history was rewritten or truncated (review finding C1).
		// Read it now, for this term: while this instance stood by, the
		// previous leader may have witnessed newer history. The checkpointer
		// also reads the witness again before every signature, because
		// `sautictl checkpoint` writes to it during the term; the shared
		// witness, not a lock, coordinates the two (CodeRabbit PR #4).
		cp, anchor, err := audit.NewAnchoredCheckpointer(ledger, keys.Signer(), witness, origin, time.Now)
		if err != nil {
			return fmt.Errorf("outbox-relay: witness store failed verification; refusing to checkpoint (runbook: docs/runbooks/audit-ledger-verification-failure.md): %w", err)
		}
		if anchor != nil {
			log.Info("checkpointer anchored on witness", "seq", anchor.Seq)
		}
		return during(lctx, func(c context.Context) error {
			return m.relayPastPoison(c, log, poisonRetry, func(c context.Context) error {
				return relay.Run(c, cfg.Platform.RelayPollInterval.Duration)
			})
		},
			// Monthly event partitions three months ahead, so no event lands in
			// the default partition (runbook: event-partition-maintenance.md).
			func(c context.Context) {
				if err := ops.MaintainEventPartitions(c, partitionMonthsAhead, 24*time.Hour, log); err != nil && !errors.Is(err, context.Canceled) {
					log.Error("event partition maintenance stopped", "err", err)
				}
			},
			func(c context.Context) { m.watchPartitions(c, log, partitionWatch, ops) },
			func(c context.Context) {
				m.checkpointEvery(c, log, cfg.Platform.CheckpointInterval.Duration, cp.Checkpoint)
			})
	}
	leader := make(chan error, 1)
	go func() { leader <- pg.RunAsLeader(ctx, opPool, leaderKey, 5*time.Second, term) }()
	log.Info("outbox-relay waiting for leadership", "env", senv, "config", cfg.Fingerprint)

	err = lifecycle.Await(ctx, stop, adminErr, leader)
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(sctx)
	return err
}

// poisonRetry is how often a relay held by a poison row reads it again.
const poisonRetry = time.Minute

// relayPastPoison runs the relay and, when a poison row holds it, keeps the
// process and the leadership term alive and tries again every so often: the
// halted gauge can then be scraped, checkpoints and partitions are kept up,
// and the relay goes on by itself once the row is corrected. An exit would do
// none of that: a supervisor's restarts reset the counter before Prometheus
// ever read it. When the term ends, this gauge and the lag are the next leader's
// to raise.
func (m *relayMetrics) relayPastPoison(ctx context.Context, log *slog.Logger, retry time.Duration, run func(context.Context) error) error {
	defer func() {
		m.halted.Set(0)
		m.lag.Set(0)
	}()
	for {
		err := run(ctx)
		if !errors.Is(err, audit.ErrPoisonRow) {
			return err
		}
		log.Error("outbox-relay held by a poison row; nothing is skipped (runbook: docs/runbooks/outbox-poison-row.md)", "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retry):
		}
	}
}
