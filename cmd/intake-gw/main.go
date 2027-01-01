// Command intake-gw answers USSD callbacks from both routes (Africa's
// Talking; the dedicated UCC code from M7) and runs Data Collection Tool 1:
// the incident and its reference exist from the first callback, answers are
// persisted as they are given, severity comes from the signed triage table,
// the location is resolved to a 500 m zone at T2, and a redial within the
// resume window continues the same incident. It refuses to start if the
// triage bundle, gazetteer or any screen fails its checks.
//
// Environment:
//
//	SAUTI_ENV                 dev | test | production
//	SAUTI_OP_DSN              operational store, role op_intake
//	SAUTI_HTTP_ADDR           callback listener (default :8080, behind HAProxy)
//	SAUTI_ADMIN_ADDR          health and metrics (default 127.0.0.1:9100)
//	SAUTI_AT_PATH_TOKEN       secret callback path token (>= 24 characters)
//	SAUTI_AT_DELIVERY_TOKEN   secret path token of the SMS delivery-report callback (>= 24 characters; unset: not served)
//	SAUTI_USSD_SERVICE_CODES  comma-separated accepted service codes; each serves callers and responders (ADR-0067)
//	SAUTI_DEVKEYS_DIR         development key directory (refused in production)
//	SAUTI_CONFIG_DIR          configuration directory (config/)
//	SAUTI_RULES_ROOT          directory holding triage-rules/ (default .)
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"time"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/intake"
	"sautihealth.com/sauti/internal/platform/africastalking"
	"sautihealth.com/sauti/internal/platform/devkeys"
	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/health"
	"sautihealth.com/sauti/internal/platform/lifecycle"
	"sautihealth.com/sauti/internal/platform/logging"
	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/obshttp"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/platform/wiring"
	"sautihealth.com/sauti/internal/respond"
)

// sweeperLeaderKey is the advisory-lock key for the abandonment sweeper
// (outbox-relay holds 7347002).
const sweeperLeaderKey = 7347003

// sweepEvery is how often the leader looks for abandoned sessions.
const sweepEvery = 15 * time.Second

// gaugeReadTimeout bounds one dead-man read: under sweepEvery, so reads do
// not pile up, and far under the staleness alert's 2 m `for` window.
const gaugeReadTimeout = 10 * time.Second

func main() {
	log := logging.Setup(os.Stderr)
	if err := run(log); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("intake-gw stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	ctx, stop, release := lifecycle.Signals()
	defer release()

	// Dropping this quietly would leave responders dialling a dead code.
	if os.Getenv("SAUTI_USSD_RESPONDER_CODES") != "" {
		return errors.New("intake-gw: SAUTI_USSD_RESPONDER_CODES is gone: every code in SAUTI_USSD_SERVICE_CODES serves responders too (ADR-0067)")
	}
	senv, err := env.Environment()
	if err != nil {
		return err
	}
	cfg, err := config.Load(os.DirFS(env.Default("SAUTI_CONFIG_DIR", "config")))
	if err != nil {
		return err
	}
	// Everyone dials the same code (ADR-0067): a registered responder gets
	// their menu, everyone else the emergency questions.
	codes := env.List("SAUTI_USSD_SERVICE_CODES")
	if err := servesNamedCode(codes, cfg.FrontDoor.USSDCode); err != nil {
		return err
	}
	if senv == "production" {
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
		return errors.New("intake-gw: production key provider (OpenBao) arrives in P0; refusing to start")
	}
	dsn, err := env.Required("SAUTI_OP_DSN")
	if err != nil {
		return err
	}
	token, err := env.Required("SAUTI_AT_PATH_TOKEN")
	if err != nil {
		return err
	}
	keys, err := devkeys.Open(env.Default("SAUTI_DEVKEYS_DIR", ".devkeys"), senv)
	if err != nil {
		return err
	}
	pool, err := pg.Connect(ctx, dsn, "intake-gw", 20)
	if err != nil {
		return err
	}
	defer lifecycle.Close(pool.Close)

	store := opstore.New(pool)
	root := env.Default("SAUTI_RULES_ROOT", ".")
	doc, sig, err := wiring.ReadTriageBundle(root, cfg.Triage.RulesFile)
	if err != nil {
		return err
	}
	exp, err := wiring.ReadExpectations(root)
	if err != nil {
		return err
	}
	// Verifies the signed triage bundle, the gazetteer in force, every screen
	// against the operator limits, and the catalogue/triage domain match.
	built, err := wiring.BuildIntake(ctx, wiring.IntakeOptions{Config: cfg, Store: store, Keys: keys, Rand: rand.Reader,
		TriageDoc: doc, TriageSig: sig, Expectations: exp, Production: senv == "production"})
	if err != nil {
		return err
	}
	svc := built.Service
	// The error screen comes before the caller's language is known.
	errorText := cfg.Screens.InternalError["en"]
	menu, err := respond.New(respond.Config{Store: store, Keys: crypto.Identifiers{Env: crypto.NewEnvelope(keys, rand.Reader)},
		Copy: cfg.Responder, Tool1: cfg.Tool1, Gazetteer: built.Gazetteer, AskReasons: cfg.Dispatch.Mode == dispatch.ModeAmended,
		ScreenLimit: cfg.Intake.DefaultScreenCharLimit, MinPerZone: cfg.Field.MinPerZone(), Tool2: cfg.Tool2,
		AskAmbulance: cfg.Flags.EMSAmbulanceRequest})
	if err != nil {
		return err
	}
	reg := metrics.NewRegistry()
	pg.ExportPool(reg, pool)
	ussd, err := africastalking.NewUSSDHandler(africastalking.USSDConfig{
		Provider: "at", PathToken: token, ServiceCodes: codes,
		ErrorText:  errorText,
		Requests:   reg.Counter("sauti_ussd_callbacks_total", "USSD callbacks received with the right path token."),
		Fallbacks:  reg.Counter("sauti_ussd_voice_fallback_total", "USSD callbacks answered with the free voice line after a processing failure."),
		Rejected:   reg.Counter("sauti_ussd_rejected_total", "USSD callbacks refused before intake (wrong service code, media type or size): the caller got no answer."),
		Duration:   reg.Histogram("sauti_ussd_callback_duration_seconds", "USSD callback duration in seconds."),
		WrongToken: reg.Counter("sauti_ussd_wrong_token_total", "Requests to the USSD route without its token: a stranger's, or the network's with an old callback URL."),
	}, wiring.FrontDoor{Report: svc, Responder: menu, Log: log,
		Failures: reg.Counter("sauti_ussd_menu_failures_total", "USSD callbacks whose number could not be looked up, or whose responder got no menu.")}, log)
	if err != nil {
		return err
	}

	callbacks := http.NewServeMux()
	callbacks.Handle("/v1/ussd/", ussd)
	if tok := os.Getenv("SAUTI_AT_DELIVERY_TOKEN"); tok != "" {
		dr, err := africastalking.NewDeliveryReportHandler(africastalking.DeliveryReportConfig{Provider: "at", PathToken: tok},
			deliveryReports{store}, log)
		if err != nil {
			return err
		}
		callbacks.Handle("/v1/sms/delivery/", dr)
	}
	public := &http.Server{
		Addr: env.Default("SAUTI_HTTP_ADDR", ":8080"), Handler: obshttp.Wrap(callbacks, obshttp.Options{Registry: reg, Service: "intake-gw"}),
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second,
	}
	admin := http.NewServeMux()
	admin.Handle("/livez", health.Handler(map[string]health.Check{}, nil))
	admin.Handle("/readyz", health.Handler(nil, map[string]health.Check{"operational_db": pool.Ping}))
	admin.Handle("/metrics", reg.Handler())
	adminSrv := health.AdminServer(env.Default("SAUTI_ADMIN_ADDR", "127.0.0.1:9100"), admin)

	errc := make(chan error, 2)
	go func() { errc <- public.ListenAndServe() }()
	go func() { errc <- adminSrv.ListenAndServe() }()
	// The dispatch watchdog (review I8) runs here, apart from dispatch-worker:
	// an incident dispatch has not touched two minutes after T2 is escalated.
	// One abandonment sweeper across all intake-gw instances (leadership by
	// advisory lock); it never blocks the request path.
	watchdog, sweeper := backstops(reg, log, intake.NewWatchdog(store, built.Incidents, intake.DispatchWatchdogAfter),
		intake.NewSweeper(store, built.Incidents, svc, cfg.Intake.AbandonAfter.Duration))
	// Tier 3 (ADR-0029 rule 8): the dead-man gauges, exported from here
	// because intake-gw survives an ivr-controller outage.
	lt := term{store: store, gauges: newEscalationGauges(reg), every: sweepEvery, watchdog: watchdog, sweeper: sweeper,
		onErr: func(err error) { log.Error("escalation gauges not updated", "err", err) },
		reports: reportGauge{store: store, log: log,
			most:   reg.Gauge("sauti_reports_from_one_number", "The most emergencies one phone number has opened in the last hour (0 on a standby, and while it cannot be read)."),
			unread: reg.Gauge("sauti_reports_from_one_number_unread", "1 while the reports per phone number cannot be read.")},
	}
	leader := make(chan error, 1)
	go func() {
		leader <- pg.RunAsLeader(ctx, pool, sweeperLeaderKey, 5*time.Second, func(lctx context.Context) error { return leaderTerm(lctx, lt) })
	}()
	log.Info("intake-gw listening", "env", senv, "config", cfg.Fingerprint, "protocol", cfg.ProtocolStatus,
		"triage", built.Triage.LogicVersion(), "gazetteer", built.Gazetteer.Version)

	err = lifecycle.Await(ctx, stop, errc, leader)
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = public.Shutdown(sctx)
	_ = adminSrv.Shutdown(sctx)
	return err
}

// term is what one leader term of intake-gw runs: the dispatch watchdog, the
// dead-man gauge loop and the abandonment sweeper.
type term struct {
	store             escalationAges
	gauges            escalationGauges
	every             time.Duration
	watchdog, sweeper backstop
	onErr             func(error) // a failed gauge read
	reports           reportGauge
}

// check is repeated until ctx ends (intake.Watchdog, intake.Sweeper).
type check interface {
	Run(ctx context.Context, every time.Duration, onErr func(error)) error
}

// backstop is a check that finds the incidents which nothing else looks after.
// Its failed runs are counted: they lose nobody's request, so without an alert
// nobody would hear of them.
type backstop struct {
	check    check
	failures *metrics.Counter
	log      *slog.Logger
	failed   string // what the log says of a failed run
}

func backstops(reg *metrics.Registry, log *slog.Logger, watchdog, sweeper check) (w, s backstop) {
	return backstop{check: watchdog, log: log, failed: "dispatch watchdog failed",
			failures: reg.Counter("sauti_dispatch_watchdog_failures_total", "Runs of the dispatch watchdog that failed, as a whole or for an incident.")},
		backstop{check: sweeper, log: log, failed: "abandonment sweep failed",
			failures: reg.Counter("sauti_abandonment_sweep_failures_total", "Runs of the abandonment sweeper that failed, as a whole or for an incident.")}
}

func (b backstop) run(ctx context.Context, every time.Duration) error {
	return b.check.Run(ctx, every, func(err error) {
		if ctx.Err() != nil {
			return // cut off by the end of the term: the next leader goes on
		}
		b.failures.Add(1)
		b.log.Error(b.failed, "err", err)
	})
}

// reportCounter counts reports per number (the operational store, op_intake).
type reportCounter interface {
	MostReportsFromOneNumber(ctx context.Context, within time.Duration) (int, error)
}

// reportGauge exports the most emergencies one number has opened in an hour.
// Its read is apart from the dead-man signal's: neither makes the other stale.
type reportGauge struct {
	store  reportCounter
	most   *metrics.Gauge
	unread *metrics.Gauge // 1 while the last read failed: 0 reports then says nothing
	log    *slog.Logger
}

// run reads the count at once and then every interval until the term ends.
func (g reportGauge) run(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	defer func() { g.most.Set(0); g.unread.Set(0) }()
	for {
		rctx, cancel := context.WithTimeout(ctx, gaugeReadTimeout)
		n, err := g.store.MostReportsFromOneNumber(rctx, time.Hour)
		cancel()
		switch {
		case err == nil:
			g.most.Set(float64(n))
			g.unread.Set(0)
		case ctx.Err() == nil:
			g.most.Set(0)
			g.unread.Set(1)
			g.log.Error("reports per number not read", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// leaderTerm starts the watchdog and the gauge loop for the term and returns
// the sweeper's result; RunAsLeader ends the term's context when it returns.
func leaderTerm(ctx context.Context, t term) error {
	go func() { _ = t.watchdog.run(ctx, t.every) }()
	go runEscalationGauges(ctx, t.store, t.gauges, t.every, t.onErr)
	go t.reports.run(ctx, t.every)
	return t.sweeper.run(ctx, t.every)
}

// runEscalationGauges reads the dead-man signal at once and then every
// interval until the term ends, when it clears the gauges.
func runEscalationGauges(ctx context.Context, store escalationAges, g escalationGauges, every time.Duration, onErr func(error)) {
	t := time.NewTicker(every)
	defer t.Stop()
	defer g.reset()
	for {
		if err := g.update(ctx, store); err != nil && ctx.Err() == nil {
			onErr(err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// escalationAges reads the dead-man signal (the operational store, op_intake).
type escalationAges interface {
	OldestUnacknowledgedEscalation(ctx context.Context) (seconds float64, incidents int, err error)
}

// escalationGauges are the dead-man signal: how many open incidents hold an
// escalation no coordinator has acknowledged, and the oldest one's age. An
// alert on the age pages the on-call engineer (P0 alerting).
// Only the leader exports them; leader is 1 while its last read succeeded,
// so the alert can tell a fresh value from a stale one (review R4).
type escalationGauges struct{ count, oldest, leader *metrics.Gauge }

func newEscalationGauges(reg *metrics.Registry) escalationGauges {
	return escalationGauges{
		count:  reg.Gauge("sauti_escalations_unacknowledged", "Open incidents with an escalation no coordinator has acknowledged."),
		oldest: reg.Gauge("sauti_escalation_oldest_unacknowledged_seconds", "Age of the oldest unacknowledged escalation (0 when none)."),
		leader: reg.Gauge("sauti_escalation_gauges_leader", "1 while this instance leads and exports the escalation gauges."),
	}
}

func (g escalationGauges) update(ctx context.Context, r escalationAges) error {
	rctx, cancel := context.WithTimeout(ctx, gaugeReadTimeout)
	defer cancel()
	// At the bound the signal goes stale even if the read never returns.
	inTime := context.AfterFunc(rctx, func() { g.leader.Set(0) })
	secs, n, err := r.OldestUnacknowledgedEscalation(rctx)
	if !inTime() && err == nil {
		err = fmt.Errorf("escalation gauge read answered after %s: %w", gaugeReadTimeout, rctx.Err())
	}
	if err != nil {
		g.leader.Set(0) // nothing fresh is exported until a read succeeds
		return err
	}
	g.count.Set(float64(n))
	g.oldest.Set(secs)
	g.leader.Set(1)
	return nil
}

// reset clears the gauges when the leader term ends.
func (g escalationGauges) reset() {
	g.count.Set(0)
	g.oldest.Set(0)
	g.leader.Set(0)
}

// deliveryRecorder stores delivery reports (the operational store, op_intake).
type deliveryRecorder interface {
	RecordDeliveryReport(ctx context.Context, r opstore.DeliveryReport) error
}

// deliveryReports bridges the provider's delivery-report callback to the
// store: codes only; an unknown message is acknowledged.
type deliveryReports struct{ store deliveryRecorder }

func (d deliveryReports) RecordDeliveryReport(ctx context.Context, r africastalking.DeliveryReport) error {
	err := d.store.RecordDeliveryReport(ctx, opstore.DeliveryReport{ProviderRef: r.MessageID, Status: r.Status,
		FailureReason: r.FailureReason, Final: r.Final})
	if errors.Is(err, opstore.ErrUnknownDelivery) {
		return africastalking.ErrUnknownMessage
	}
	return err
}

// servesNamedCode refuses to start when the texts tell people to dial a code
// that this process would turn away (F-34).
func servesNamedCode(codes []string, named string) error {
	if !slices.Contains(codes, named) {
		return fmt.Errorf("intake-gw: config/front-door.yaml tells people to dial %s, and SAUTI_USSD_SERVICE_CODES does not serve it", named)
	}
	return nil
}
