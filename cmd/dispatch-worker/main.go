// Command dispatch-worker decides who is alerted and when (Build Prompt
// §10.4; ADR-0024). One leader across all instances claims incidents whose
// dispatch wake has come — most urgent first — reads their facts, runs the
// pure planner, records each action through the dispatch functions of the
// operational store, delivers what is undelivered, and stores the next
// wake. It keeps no dispatch state of its own: a restart or a failover
// resumes from the store, with no lost or duplicate alert (scenario 14).
//
// Environment:
//
//	SAUTI_ENV          dev | test | production
//	SAUTI_OP_DSN       operational store, role op_dispatch
//	SAUTI_ADMIN_ADDR   health and metrics (default 127.0.0.1:9102)
//	SAUTI_CONFIG_DIR   configuration directory (config/)
//	SAUTI_DEVKEYS_DIR  development key directory (refused in production)
//	SAUTI_AT_API_KEY   Africa's Talking API key (secret); unset: simulated delivery (dev/test only)
//	SAUTI_AT_USERNAME  Africa's Talking application username (default sandbox)
//	SAUTI_AT_SMS_URL   messaging base URL (default https://api.sandbox.africastalking.com)
//	SAUTI_AT_SENDER_ID alphanumeric sender ID (required in production)
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"
	"uuid"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/platform/africastalking"
	"sautihealth.com/sauti/internal/platform/channels"
	"sautihealth.com/sauti/internal/platform/devkeys"
	"sautihealth.com/sauti/internal/platform/egress"
	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/health"
	"sautihealth.com/sauti/internal/platform/lifecycle"
	"sautihealth.com/sauti/internal/platform/logging"
	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/platform/wiring"
)

// leaderKey is the advisory-lock key for the dispatch leader (outbox-relay
// holds 7347002, the abandonment sweeper 7347003).
const leaderKey = 7347004

const (
	poll  = time.Second      // how often the leader looks for due incidents
	batch = 50               // incidents claimed per pass
	lease = 30 * time.Second // a claimed incident is retried after this if the pass dies
)

func main() {
	log := logging.Setup(os.Stderr)
	if err := run(log); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("dispatch-worker stopped", "err", err)
		os.Exit(1)
	}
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
	if senv == "production" {
		return refuseProduction(cfg)
	}
	dsn, err := env.Required("SAUTI_OP_DSN")
	if err != nil {
		return err
	}
	pool, err := pg.Connect(ctx, dsn, "dispatch-worker", 10)
	if err != nil {
		return err
	}
	defer lifecycle.Close(pool.Close)
	store := opstore.New(pool)
	reg := metrics.NewRegistry()
	pg.ExportPool(reg, pool)
	msg, err := pickMessenger(senv, os.Getenv("SAUTI_AT_API_KEY"), func() (messenger, error) {
		return smsChannel(ctx, cfg, store, senv)
	}, reg, log)
	if err != nil {
		return err
	}
	built, err := wiring.BuildDispatch(ctx, wiring.DispatchOptions{Config: cfg, Store: store, Deliverer: msg, Notifier: msg,
		Suspension: store, Production: senv == "production"})
	if err != nil {
		return err
	}

	// Review I8: a stalled leader is not ready, and the metrics show how late
	// dispatch is, so an alert reaches a person; intake-gw's watchdog
	// escalates untouched incidents independently of this process.
	passFailures := reg.Counter("sauti_dispatch_pass_failures_total", "Dispatch passes that failed and were escalated.")
	gauges := newDispatchGauges(reg)
	gauges.exportPassAge(reg, built.Engine.LastPass)
	suspendedGauge := reg.Gauge("sauti_dispatch_suspended", "1 while dispatch is suspended (O6).")
	admin := http.NewServeMux()
	admin.Handle("/livez", health.Handler(map[string]health.Check{}, nil))
	admin.Handle("/readyz", health.Handler(nil, map[string]health.Check{
		"operational_db": pool.Ping,
		"dispatch_loop": func(context.Context) error {
			if err := gauges.canTakeOver(); err != nil {
				return err
			}
			return dispatchLoopReady(gauges.term.Load() != nil, built.Engine.LastPass(), time.Now())
		},
	}))
	admin.Handle("/metrics", reg.Handler())
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			if err := gauges.readOverdue(ctx, store); err != nil && ctx.Err() == nil {
				log.Error("overdue dispatch not read", "err", err)
			}
			if on, err := store.DispatchSuspended(ctx); err == nil {
				suspendedGauge.Set(map[bool]float64{true: 1}[on])
			}
			select {
			case <-ctx.Done():
				return
			case <-t.C:
			}
		}
	}()
	adminSrv := adminServer(env.Default("SAUTI_ADMIN_ADDR", "127.0.0.1:9102"), admin)
	adminErr := make(chan error, 1)
	go func() { adminErr <- adminSrv.ListenAndServe() }()

	onErr := func(id uuid.UUID, err error) {
		if errors.Is(err, dispatch.ErrStoppingRuleBreached) {
			// O6: an alarm for the coordinator and the PI; resuming is a
			// logged staff decision (sautictl dispatch resume, or the console).
			log.Error("DISPATCH SUSPENDED by the stopping rule; responders are not being alerted", "err", err)
			return
		}
		passFailures.Add(1)
		log.Error("dispatch pass failed", "incident", id, "err", err)
	}
	leaderErr := make(chan error, 1)
	go func() {
		leaderErr <- pg.RunAsLeader(ctx, pool, leaderKey, 5*time.Second, func(lctx context.Context) error {
			err := lead(lctx, gauges, built.Engine.LastProgress, func(lctx context.Context) error {
				// The availability-expiry reminders (review focus 4) run with the
				// leader, each period once.
				go func() {
					_ = dispatch.Reminders{Store: store, Sender: msg}.Run(lctx, time.Minute,
						func(err error) { log.Error("availability reminder failed", "err", err) })
				}()
				return built.Engine.Run(lctx, poll, batch, lease, onErr)
			})
			if s, ok := errors.AsType[*lifecycle.Stalled](err); ok {
				log.Error("DISPATCH LOOP STALLED; this instance steps down for a standby", "after", stallLimit, "still_running", s.Running())
			}
			return err
		})
	}()

	log.Info("dispatch-worker starting", "env", senv, "config", cfg.Fingerprint, "mode", built.Params.Mode,
		"dispatch_logic", built.LogicVersion, "gazetteer", built.Gazetteer.Version)

	err = lifecycle.Await(ctx, stop, adminErr, leaderErr)
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = adminSrv.Shutdown(sctx)
	return err
}

// dispatchGauges let an alert tell a silent dispatch from a healthy one
// (V-01): which instance leads, whether the overdue age is fresh, and how often
// a leader stalled. stalled is the last such term.
type dispatchGauges struct {
	leader, overdue, overdueReadOK *metrics.Gauge
	stalls                         *metrics.Counter
	stalled                        atomic.Pointer[lifecycle.Stalled]
	term                           atomic.Pointer[time.Time] // when the term began; nil on a standby
}

func newDispatchGauges(reg *metrics.Registry) *dispatchGauges {
	g := &dispatchGauges{
		leader:        reg.Gauge("sauti_dispatch_leader", "1 while this instance leads dispatch."),
		overdue:       reg.Gauge("sauti_dispatch_oldest_overdue_seconds", "How late the most overdue dispatch wake is."),
		overdueReadOK: reg.Gauge("sauti_dispatch_overdue_read_ok", "1 after a successful read of the overdue dispatch wakes, 0 after a failed one."),
		stalls:        reg.Counter("sauti_dispatch_stalls_total", "Leader terms that ended because the dispatch loop had stalled."),
	}
	reg.GaugeFunc("sauti_dispatch_loop_stuck", "1 while a stalled dispatch loop still runs, so that this instance cannot lead until it is restarted.", func() float64 {
		if g.canTakeOver() != nil {
			return 1
		}
		return 0
	})
	return g
}

// exportPassAge exports how long the leader has gone without a successful pass.
// It counts from the start of the term until the term has its first pass: a
// leader that never completes one must not look healthy.
func (g *dispatchGauges) exportPassAge(reg *metrics.Registry, lastPass func() time.Time) {
	reg.GaugeFunc("sauti_dispatch_last_pass_age_seconds", "Seconds since the leader's last successful pass, or since its term began if it has completed none (0 on a standby).", func() float64 {
		since := g.term.Load()
		if since == nil {
			return 0
		}
		if last := lastPass(); last.After(*since) {
			since = &last
		}
		return time.Since(*since).Seconds()
	})
}

// lead runs one leader term with the leader gauge at 1, and 0 again however
// the term ends. A term without progress for stallLimit ends (F-20), so that
// the standby takes over.
func lead(ctx context.Context, g *dispatchGauges, lastProgress func() time.Time, run func(context.Context) error) error {
	began := time.Now()
	g.term.Store(&began)
	defer g.term.Store(nil)
	g.leader.Set(1)
	defer g.leader.Set(0)
	err := lifecycle.StepDownOnStall(ctx, lastProgress, stallLimit, run)
	if s, ok := errors.AsType[*lifecycle.Stalled](err); ok {
		g.stalled.Store(s)
		g.stalls.Add(1)
	}
	return err
}

// canTakeOver fails while a stalled loop that ignored its context is still
// running: until it returns, pg.RunAsLeader does not campaign.
func (g *dispatchGauges) canTakeOver() error {
	if s := g.stalled.Load(); s != nil && s.Running() {
		return errors.New("a stalled dispatch loop is still running: this instance cannot lead until it is restarted")
	}
	return nil
}

// overdueReader reads how late the most overdue dispatch wake is.
type overdueReader interface {
	OldestOverdueDispatch(ctx context.Context) (time.Duration, error)
}

// readOverdue exports the overdue age; a failed read keeps the last age and
// marks it unread.
func (g *dispatchGauges) readOverdue(ctx context.Context, r overdueReader) error {
	d, err := r.OldestOverdueDispatch(ctx)
	if err != nil {
		g.overdueReadOK.Set(0)
		return err
	}
	g.overdue.Set(d.Seconds())
	g.overdueReadOK.Set(1)
	return nil
}

// adminServer serves health and metrics. Every phase of a connection is
// bounded, so a client cannot hold one open wherever SAUTI_ADMIN_ADDR
// exposes the listener; writes allow for the 2 s health checks.
func adminServer(addr string, h http.Handler) *http.Server {
	return health.AdminServer(addr, h)
}

// messenger is what dispatch-worker sends: alerts and stand-downs,
// caller notices, availability reminders.
type messenger interface {
	dispatch.Deliverer
	dispatch.Notifier
	dispatch.ReminderSender
}

// pickMessenger chooses the channel. Production refuses to start until the
// key provider exists (P0: the worker opens responders' and callers'
// numbers). With Africa's Talking credentials the worker sends real SMS
// (the sandbox by default); without them it simulates delivery, logging
// identifiers only (development and tests). Either way the results are counted.
// refuseProduction is the production start gate. It runs before the worker
// opens the operational store, so a host without OpenBao never connects
// (ADR-0078).
func refuseProduction(cfg config.Bundle) error {
	if err := checkProductionSMS(); err != nil {
		return err
	}
	if err := cfg.ProductionReady(); err != nil {
		return err
	}
	dsn, err := env.Required("SAUTI_OP_DSN")
	if err != nil {
		return err
	}
	if err := pg.RequireVerifiedTLS(dsn); err != nil {
		return err
	}
	return errors.New("dispatch-worker: production key provider (OpenBao) arrives in P0; refusing to start")
}

func pickMessenger(senv, apiKey string, real func() (messenger, error), reg *metrics.Registry, log *slog.Logger) (smsResults, error) {
	if senv == "production" {
		return smsResults{}, errors.New("dispatch-worker: production key provider (OpenBao) arrives in P0; refusing to start")
	}
	var m messenger = simMessenger{log: log}
	if apiKey != "" {
		var err error
		if m, err = real(); err != nil {
			return smsResults{}, err
		}
	}
	return newSMSResults(m, reg, log), nil
}

// checkProductionSMS refuses a production worker whose texts reach nobody:
// no key simulates them, the sandbox swallows them, and without Sauti's
// sender ID a responder cannot tell who is texting (F-62).
func checkProductionSMS() error {
	for _, key := range []string{"SAUTI_AT_API_KEY", "SAUTI_AT_SENDER_ID", "SAUTI_AT_SMS_URL", "SAUTI_AT_USERNAME"} {
		if _, err := env.Required(key); err != nil {
			return fmt.Errorf("dispatch-worker: production SMS: %w", err)
		}
	}
	if u, err := url.Parse(os.Getenv("SAUTI_AT_SMS_URL")); err != nil || egress.Loopback(u) || u.Hostname() == africastalking.SandboxHost ||
		strings.TrimSpace(os.Getenv("SAUTI_AT_USERNAME")) == africastalking.SandboxUser {
		return errors.New("dispatch-worker: production SMS: SAUTI_AT_SMS_URL and SAUTI_AT_USERNAME name a test service that delivers to nobody")
	}
	return nil
}

// smsChannel is the Africa's Talking SMS channel over the egress client.
func smsChannel(ctx context.Context, cfg config.Bundle, store *opstore.Store, senv string) (messenger, error) {
	client, err := smsClient(senv)
	if err != nil {
		return nil, err
	}
	keys, err := devkeys.Open(env.Default("SAUTI_DEVKEYS_DIR", ".devkeys"), senv)
	if err != nil {
		return nil, err
	}
	gaz, err := gazetteerInForce(ctx, store.Snapshot)
	if err != nil {
		return nil, err
	}
	// Decisions 1, 2 and 6 sit behind one amendment: location in SMS follows
	// the dispatch mode.
	return channels.NewSMS(channels.SMSConfig{Directory: store, Opener: crypto.NewEnvelope(keys, rand.Reader), Sender: client,
		Templates: cfg.SMS, Tool1: cfg.Tool1, Gazetteer: gaz, Amended: cfg.Dispatch.Mode == dispatch.ModeAmended})
}

// smsClient is the Africa's Talking client that the environment describes.
func smsClient(senv string) (*africastalking.SMSClient, error) {
	base := env.Default("SAUTI_AT_SMS_URL", "https://"+africastalking.SandboxHost)
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	client, err := africastalking.NewSMSClient(africastalking.SMSConfig{BaseURL: base, Username: env.Default("SAUTI_AT_USERNAME", africastalking.SandboxUser),
		APIKey: os.Getenv("SAUTI_AT_API_KEY"), SenderID: os.Getenv("SAUTI_AT_SENDER_ID"),
		HTTP: egress.NewClient([]string{u.Hostname()}, 10*time.Second)})
	if err != nil {
		return nil, err
	}
	if senv != "production" {
		if err := client.TestOnly(); err != nil {
			return nil, err
		}
	}
	return client, nil
}

// snapshotTimeout bounds the startup read of the gazetteer in force (as
// wiring.BuildDispatch bounds its own).
const snapshotTimeout = 30 * time.Second

// gazetteerInForce reads the gazetteer under a deadline of its own: the read
// runs before the health endpoints exist, and the run context brings only
// cancellation, so a stalled database would otherwise hold the start until a
// signal (CodeRabbit PR #11).
func gazetteerInForce(ctx context.Context, read func(context.Context) (location.File, error)) (location.File, error) {
	sctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()
	return read(sctx)
}

// simMessenger logs each message (identifiers only, never a number).
type simMessenger struct{ log *slog.Logger }

func (s simMessenger) Deliver(_ context.Context, d dispatch.Delivery) (string, error) {
	s.log.Info("simulated delivery", "purpose", d.Purpose, "channel", d.Channel, "incident", d.IncidentID,
		"alert", d.AlertID, "responder", d.ResponderID, "role", d.Role)
	return "sim-" + d.AttemptID.String()[:8], nil
}

func (s simMessenger) Notify(_ context.Context, n dispatch.Notice) (string, error) {
	s.log.Info("simulated caller notice", "kind", n.Kind, "incident", n.IncidentID)
	return "sim-" + n.AttemptID.String()[:8], nil
}

func (s simMessenger) NotifyFacility(_ context.Context, incidentID uuid.UUID, facility string) (string, error) {
	s.log.Info("simulated facility SMS", "incident", incidentID, "facility", facility)
	return "sim-facility", nil
}

func (s simMessenger) Remind(_ context.Context, r dispatch.Reminder) (string, error) {
	s.log.Info("simulated availability reminder", "responder", r.ResponderID, "until", r.Until)
	return "sim-reminder", nil
}

// stallLimit is how old the leader's last successful pass may be before it
// reports not ready (review I8), and its last progress before it steps down
// (F-20).
const stallLimit = 2 * time.Minute

// dispatchLoopReady fails for a leader whose loop has not completed a pass
// within stallLimit; a standby is ready (it can take over).
func dispatchLoopReady(leading bool, last, now time.Time) error {
	if !leading {
		return nil
	}
	if last.IsZero() || now.Sub(last) > stallLimit {
		return errors.New("dispatch loop stalled: no successful pass within the limit")
	}
	return nil
}
