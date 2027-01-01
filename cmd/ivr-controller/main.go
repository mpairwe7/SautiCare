// Command ivr-controller runs the toll-free voice line (Build Prompt §10.2)
// through Asterisk ARI: the same Tool 1 questions in recorded Luganda or
// English, answered on the keypad, with the same incident events, triage,
// location, deduplication and resume as USSD. Nothing is recorded. It refuses
// to start if the triage bundle, gazetteer or any screen fails its checks.
//
// Environment:
//
//	SAUTI_ENV             dev | test | production
//	SAUTI_OP_DSN          operational store, role op_ivr
//	SAUTI_ARI_URL         Asterisk HTTP server, never public (default http://127.0.0.1:8088)
//	SAUTI_ARI_USER        ARI user (default sauti)
//	SAUTI_ARI_PASSWORD    ARI password (secret; OpenBao in production)
//	SAUTI_ARI_APP         Stasis application (default sauti-ivr)
//	SAUTI_ARI_ALERT_APP   Stasis application of outbound alert calls (default sauti-alerts)
//	SAUTI_ARI_DIAL        endpoint template for alert calls, with {number} (e.g. PJSIP/{number}@sauti-trunk); unset: no voice alerts
//	SAUTI_ARI_CALLER_ID   the number responders see on an alert call (placeholder until P0)
//	SAUTI_COORDINATOR_DIAL the coordinator line rung about every escalation (endpoint; placeholder until P0); unset: no escalation calls
//	SAUTI_COORDINATOR_LINES calls the coordinator line takes at once (default 1): never rung twice at once
//	SAUTI_OUTBOUND_LINES  the most calls that Sauti has open at once, so that lines of the trunk stay free for callers (1-500); unset: no limit
//	SAUTI_ARI_CALLER_ID also the number both parties of the masked bridge see (the bridge needs it and SAUTI_ARI_DIAL)
//	SAUTI_OUTBOUND_NO_INPUT an answered forwarding or coordinator call with no key for this long is hung up (default 2m; 1m-10m)
//	SAUTI_ADMIN_ADDR      health and metrics (default 127.0.0.1:9101)
//	SAUTI_DEVKEYS_DIR     development key directory (refused in production)
//	SAUTI_CONFIG_DIR      configuration directory (config/)
//	SAUTI_RULES_ROOT      directory holding triage-rules/ (default .)
package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/platform/ari"
	"sautihealth.com/sauti/internal/platform/devkeys"
	"sautihealth.com/sauti/internal/platform/env"
	"sautihealth.com/sauti/internal/platform/health"
	"sautihealth.com/sauti/internal/platform/ivr"
	"sautihealth.com/sauti/internal/platform/lifecycle"
	"sautihealth.com/sauti/internal/platform/logging"
	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/platform/wiring"
)

// speechAssist stays unread on the live call path: keypad Tool 1 is
// required, the ARI client cannot record (ADR-0023), and speech_assist
// remains false. BuildSpeechAssist still runs so the flag is enforced at
// start-up (ADR-0052). Production takes the same path before OpenBao
// (ADR-0078).
func refuseProductionSpeech(cfg config.Bundle, senv string) error {
	if _, err := wiring.BuildSpeechAssist(cfg, senv, os.Getenv("SAUTI_ASR_URL")); err != nil {
		return err
	}
	return wiring.RefuseLiveSpeechAssist(cfg)
}

func main() {
	log := logging.Setup(os.Stderr)
	if err := run(log); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("ivr-controller stopped", "err", err)
		os.Exit(1)
	}
}

// eventStream reports whether the ARI event stream is up (ari.Client).
type eventStream interface{ EventsConnected() bool }

// errNoEvents fails readiness while the ARI event stream is down: no call
// can be served, and Asterisk's dialplan sends callers to a coordinator.
var errNoEvents = errors.New("ari event stream disconnected")

// alertCallsLeaderKey is the advisory-lock key of the outbound-call leader
// (outbox-relay 7347002, sweeper 7347003, dispatch-worker 7347004).
const alertCallsLeaderKey = 7347005

// readiness lists what the voice line needs to serve a call: the
// operational store and the ARI event stream (review I4).
func readiness(db health.Check, events eventStream) map[string]health.Check {
	return map[string]health.Check{
		"operational_db": db,
		"ari_events": func(context.Context) error {
			if !events.EventsConnected() {
				return errNoEvents
			}
			return nil
		},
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
	catalogue, unread := readCatalogue(env.Default("SAUTI_PROMPTS_CATALOGUE", "telephony/prompts/catalogue.yaml"))
	if senv == "production" {
		if unread != nil {
			return unread
		}
		if err := checkProductionVoice(cfg.FrontDoor.FreeNumber, catalogue,
			env.Default("SAUTI_SOUNDS_DIR", "/var/lib/asterisk/sounds")); err != nil {
			return err
		}
		if err := cfg.ProductionReady(); err != nil {
			return err
		}
		if err := refuseProductionSpeech(cfg, senv); err != nil {
			return err
		}
		dsn, err := env.Required("SAUTI_OP_DSN")
		if err != nil {
			return err
		}
		if err := pg.RequireVerifiedTLS(dsn); err != nil {
			return err
		}
		return errors.New("ivr-controller: production key provider (OpenBao) arrives in P0; refusing to start")
	}
	if _, err := wiring.BuildSpeechAssist(cfg, senv, os.Getenv("SAUTI_ASR_URL")); err != nil {
		return err
	}
	if err := wiring.RefuseLiveSpeechAssist(cfg); err != nil {
		return err
	}
	dsn, err := env.Required("SAUTI_OP_DSN")
	if err != nil {
		return err
	}
	password, err := env.Required("SAUTI_ARI_PASSWORD")
	if err != nil {
		return err
	}
	keys, err := devkeys.Open(env.Default("SAUTI_DEVKEYS_DIR", ".devkeys"), senv)
	if err != nil {
		return err
	}
	pool, err := pg.Connect(ctx, dsn, "ivr-controller", 10)
	if err != nil {
		return err
	}
	defer lifecycle.Close(pool.Close)

	root := env.Default("SAUTI_RULES_ROOT", ".")
	doc, sig, err := wiring.ReadTriageBundle(root, cfg.Triage.RulesFile)
	if err != nil {
		return err
	}
	exp, err := wiring.ReadExpectations(root)
	if err != nil {
		return err
	}
	store := opstore.New(pool)
	built, err := wiring.BuildIntake(ctx, wiring.IntakeOptions{Config: cfg, Store: store, Keys: keys, Rand: rand.Reader,
		TriageDoc: doc, TriageSig: sig, Expectations: exp, Production: senv == "production"})
	if err != nil {
		return err
	}
	if err := cmp.Or(unread, checkCatalogue(catalogue, ivr.Recordings(built.Machine.AllPrompts(), cfg))); err != nil {
		if senv == "production" {
			return err
		}
		log.Warn("a call would be silent where a recording is missing", "err", err)
	}
	client, err := ari.New(ari.Config{
		BaseURL: env.Default("SAUTI_ARI_URL", "http://127.0.0.1:8088"), User: env.Default("SAUTI_ARI_USER", "sauti"),
		Password: password, App: env.Default("SAUTI_ARI_APP", "sauti-ivr"), Timeout: 5 * time.Second,
	})
	if err != nil {
		return err
	}
	// A handed-over call's caller ID is masked by the fallback dialplan
	// (SAUTI_CALLER_ID in extensions.conf), never by an ARI request (rule 5).
	reg := metrics.NewRegistry()
	pg.ExportPool(reg, pool)
	dial, line, callerID := os.Getenv("SAUTI_ARI_DIAL"), os.Getenv("SAUTI_COORDINATOR_DIAL"), os.Getenv("SAUTI_ARI_CALLER_ID")
	ids := crypto.Identifiers{Env: crypto.NewEnvelope(keys, rand.Reader)}
	opt := callOptions(reg, store, ids, cfg.Intake.ResumeWindow.Duration, log, dial, callerID)
	opt.SilentToCoordinator = cfg.Flags.SilentToCoordinator
	ctrl := ivr.New(client, built.Service, log, opt)

	admin := http.NewServeMux()
	admin.Handle("/livez", health.Handler(map[string]health.Check{}, nil))
	// The outbound leader's stream joins readiness (a no-op on instances that
	// do not lead); the map is complete before the admin server starts.
	ready := readiness(pool.Ping, client)
	outbound := &outboundStatus{}
	ready["outbound_events"] = outboundReady(outbound)
	exportVoice(reg, client.EventsConnected, outbound, ctrl)
	admin.Handle("/readyz", health.Handler(nil, ready))
	// Speech health is optional assist. A down sidecar must not mark the
	// voice line unready: keypad Tool 1 remains required (ADR-0053).
	speechCheck := wiring.SpeechHealth(cfg, os.Getenv("SAUTI_ASR_URL"))
	admin.HandleFunc("GET /speechz", func(w http.ResponseWriter, r *http.Request) {
		sctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if err := speechCheck(sctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"fail","speech_assist":"fail"}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":"ok","speech_assist":"ok"}`))
	})
	admin.Handle("/metrics", reg.Handler())
	adminSrv := health.AdminServer(env.Default("SAUTI_ADMIN_ADDR", "127.0.0.1:9101"), admin)

	// Outbound calls (M2 Part B; scenarios 7–9, 11): an alert still pending
	// after voice_fallback_after rings the responder; forwarded health centres
	// are called (both need SAUTI_ARI_DIAL); every escalation rings the
	// coordinator line (SAUTI_COORDINATOR_DIAL), whichever else is set. One
	// leader places the calls and alone holds the outbound application's
	// websocket (outboundTerm).
	var placeCalls func(context.Context) error
	if dial != "" || line != "" {
		alertApp := env.Default("SAUTI_ARI_ALERT_APP", "sauti-alerts")
		most, err := outgoingSetting(os.Getenv("SAUTI_OUTBOUND_LINES"))
		if err != nil {
			return err
		}
		ariConfig := ari.Config{
			BaseURL: env.Default("SAUTI_ARI_URL", "http://127.0.0.1:8088"), User: env.Default("SAUTI_ARI_USER", "sauti"),
			Password: password, App: alertApp, Timeout: 5 * time.Second,
		}
		if most > 0 {
			ariConfig.ChannelPrefix = ivr.OutgoingPrefix
		}
		alertClient, err := ari.New(ariConfig)
		if err != nil {
			return err
		}
		var lines *ivr.OutgoingLines
		if most > 0 {
			if lines, err = ivr.NewOutgoingLines(most, alertClient.ListChannels, log); err != nil {
				return err
			}
		}
		reg.GaugeFunc("sauti_ivr_outbound_lines_full", "1 while calls that Sauti places wait for one of SAUTI_OUTBOUND_LINES.",
			func() float64 { return map[bool]float64{true: 1}[lines.Full()] })
		noInput, err := noInputSetting(os.Getenv("SAUTI_OUTBOUND_NO_INPUT"))
		if err != nil {
			return err
		}
		notPlaced := reg.Counter("sauti_ivr_calls_not_placed_total", "Calls that Sauti wanted to place and could not: Asterisk refused one, or a round of calls failed.")
		onErr := func(err error) {
			notPlaced.Add(1)
			log.Error("outbound calls failed", "err", err)
		}
		out := ivr.Outbound{ARI: alertClient, App: alertApp, Log: log}
		var loops []func(context.Context) error
		if dial != "" {
			calls, err := ivr.NewAlertCalls(ivr.AlertCallsConfig{ARI: alertClient, Store: store, Opener: crypto.NewEnvelope(keys, rand.Reader),
				Dial: dial, CallerID: callerID, After: cfg.Dispatch.VoiceFallbackAfter.Duration, Copy: cfg.Responder,
				AskReasons: cfg.Dispatch.Mode == dispatch.ModeAmended, Gazetteer: built.Gazetteer, Log: log, Lines: lines, NotPlaced: notPlaced})
			if err != nil {
				return err
			}
			// Forwarded health centres are called (press 1 to acknowledge).
			forwards, err := ivr.NewForwardCalls(ivr.ForwardCallsConfig{ARI: alertClient, Store: store, Dial: dial, CallerID: callerID,
				Gazetteer: built.Gazetteer, Log: log, NoInput: noInput, Lines: lines, NotPlaced: notPlaced})
			if err != nil {
				return err
			}
			out.Alerts, out.Forwards = calls, forwards
			// The masked bridge (Build Prompt §10.5): responders and callers
			// reach each other through Sauti's number; nothing is recorded.
			if callerID != "" {
				if out.Bridge, err = ivr.NewBridge(ivr.BridgeConfig{ARI: alertClient, Store: store, Keys: ids,
					Opener: crypto.NewEnvelope(keys, rand.Reader), App: alertApp, Dial: dial, CallerID: callerID, Languages: cfg.Responder.Languages, Log: log}); err != nil {
					return err
				}
			} else {
				log.Warn("SAUTI_ARI_CALLER_ID is not set: no masked bridge (the other party would see no Sauti number)")
			}
			loops = append(loops,
				func(lctx context.Context) error { return calls.Run(lctx, 2*time.Second, onErr) },
				func(lctx context.Context) error { return forwards.Run(lctx, 2*time.Second, onErr) })
			// The ward's 912 dispatch centre hears of each red incident
			// (ADR-0063, Option A). It ships off.
			if cfg.Flags.EMSDeskNotify {
				if out.Desk, err = ivr.NewDeskCalls(ivr.DeskCallsConfig{ARI: alertClient, Store: store, Dial: dial, CallerID: callerID,
					Gazetteer: built.Gazetteer, Log: log, Lines: lines, NotPlaced: notPlaced}); err != nil {
					return err
				}
				loops = append(loops, func(lctx context.Context) error { return out.Desk.Run(lctx, 2*time.Second, onErr) })
			}
		} else {
			log.Warn("SAUTI_ARI_DIAL is not set: no voice alerts or forwarding calls (SMS and the USSD menu only)")
		}
		// Every escalation rings the coordinator line until acknowledged
		// (rule 3.14).
		if line != "" {
			atOnce := 1
			if v := os.Getenv("SAUTI_COORDINATOR_LINES"); v != "" {
				if atOnce, err = strconv.Atoi(v); err != nil || atOnce < 1 || atOnce > 50 {
					return fmt.Errorf("SAUTI_COORDINATOR_LINES must be 1-50, got %q", v)
				}
			}
			// Tier 2 (ADR-0029 rule 8): the backup line rings as well after
			// escalation.backup_after_calls unanswered rings. UX-7 refuses
			// production without it.
			backup := os.Getenv("SAUTI_COORDINATOR_BACKUP_DIAL")
			if backup == "" {
				log.Warn("SAUTI_COORDINATOR_BACKUP_DIAL is not set: an unanswered escalation rings only the coordinator line")
			}
			coordinator := ivr.CoordinatorCallsConfig{ARI: alertClient, Store: store, Endpoint: line,
				CallerID: callerID, Gazetteer: built.Gazetteer, Lines: atOnce, Log: log, NoInput: noInput,
				BackupEndpoint: backup, BackupAfterCalls: cfg.Dispatch.Escalation.BackupAfterCalls, NotPlaced: notPlaced}
			if cfg.Flags.RedToCoordinator || cfg.Flags.SilentToCoordinator {
				coordinator.Callers = ivr.CallersPutThrough(alertClient.ListChannels)
			}
			if out.Coordinator, err = ivr.NewCoordinatorCalls(coordinator); err != nil {
				return err
			}
			loops = append(loops, func(lctx context.Context) error { return out.Coordinator.Run(lctx, 5*time.Second, onErr) })
		} else {
			log.Warn("SAUTI_COORDINATOR_DIAL is not set: escalations are not rung to coordinators")
		}
		outbound.connected = alertClient.EventsConnected // before the leader runs: its atomic store publishes it
		placeCalls = outboundTerm(alertClient.Events, outbound, out, loops...)
	} else {
		log.Warn("SAUTI_ARI_DIAL and SAUTI_COORDINATOR_DIAL are not set: no outbound calls")
	}

	// Nothing runs until every setting has been read: a refused one must not
	// leave a call, or the leader lock, behind.
	adminErr := make(chan error, 1)
	go func() { adminErr <- adminSrv.ListenAndServe() }()
	calls := make(chan error, 1)
	go func() { calls <- ctrl.Run(ctx, client) }()
	running := []<-chan error{calls}
	if placeCalls != nil {
		leader := make(chan error, 1)
		go func() { leader <- pg.RunAsLeader(ctx, pool, alertCallsLeaderKey, 5*time.Second, placeCalls) }()
		running = append(running, leader)
	}
	go watchVersion(ctx, client, reg.Gauge("sauti_ivr_asterisk_unsupported", "1 when Asterisk is not a release that Sauti supports, or does not tell its version."), log)
	log.Info("ivr-controller running", "env", senv, "config", cfg.Fingerprint, "protocol", cfg.ProtocolStatus,
		"triage", built.Triage.LogicVersion(), "gazetteer", built.Gazetteer.Version)

	// Live calls are handed to a coordinator before the process exits.
	err = lifecycle.Await(ctx, stop, adminErr, running...)
	if errors.Is(err, lifecycle.ErrNotStopped) {
		// Escalations still being retried are reported lost before the exit
		// (the runbook recovers them from the log's call IDs).
		ctrl.FlushLost()
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = adminSrv.Shutdown(sctx)
	return err
}

// callOptions tunes the toll-free line's calls. Something is offered before
// the emergency questions only where this process can call out: without a dial
// template and a caller ID there is no bridge to connect to.
func callOptions(reg *metrics.Registry, store ivr.DoorStore, ids ivr.BridgeKeys, resume time.Duration, log *slog.Logger, dial, callerID string) ivr.Options {
	// A hand-over escalation still refused after its retries is lost; the
	// runbook recovers it with sautictl incident escalate-handover.
	lost := reg.Counter("sauti_ivr_handover_escalation_lost_total", "Hand-over escalations still refused after 10 minutes of retries.")
	o := ivr.Options{NoInput: 15 * time.Second, MaxReprompts: 2, MaxNoMatch: 3,
		OpTimeout: 3 * time.Second, PromptMax: 30 * time.Second, App: env.Default("SAUTI_ARI_APP", "sauti-ivr"),
		OnEscalationLost: func() { lost.Add(1) },
		LookupFailures:   reg.Counter("sauti_ivr_lookup_failures_total", "Callers who heard the emergency questions because Sauti could not look their number up, or whose waiting report could not ring the coordinator line."),
		DroppedAtDoor:    reg.Counter("sauti_ivr_dropped_at_door_total", "Calls that ended, or went to a coordinator, while the caller was offered a choice."),
		Calls:            reg.Counter("sauti_ivr_calls_total", "Calls that Asterisk gave to Sauti."),
		HandedOver:       reg.Counter("sauti_ivr_handed_over_total", "Calls put through to a coordinator because Sauti could not go on."),
		PutThrough:       reg.Counter("sauti_ivr_put_through_total", "Red and silent callers put through to a coordinator as intended.")}
	if dial != "" && callerID != "" {
		o.Beside = &sync.WaitGroup{}
		o.Offers = ivr.Offers(store, ids, resume, o.Beside, o.LookupFailures, log)
	}
	return o
}

// outgoingSetting reads SAUTI_OUTBOUND_LINES (0: no limit).
func outgoingSetting(v string) (int, error) {
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > 500 {
		return 0, fmt.Errorf("SAUTI_OUTBOUND_LINES must be 1-500, got %q", v)
	}
	return n, nil
}

// noInputSetting reads SAUTI_OUTBOUND_NO_INPUT: how long an answered
// forwarding or coordinator call may go without a key before Sauti hangs up,
// freeing the line (unset: ivr.DefaultNoInput). Bounded so a prompt is
// always heard in full and a line is never held for long.
func noInputSetting(v string) (time.Duration, error) {
	if v == "" {
		return ivr.DefaultNoInput, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < time.Minute || d > 10*time.Minute {
		return 0, fmt.Errorf("SAUTI_OUTBOUND_NO_INPUT must be a duration from 1m to 10m, got %q", v)
	}
	return d, nil
}

// outboundPoll is how often the outbound leader checks its event stream.
var outboundPoll = 500 * time.Millisecond

// outboundStatus is whether this instance holds the outbound leadership, and
// its event stream's state (set before the leader runs).
type outboundStatus struct {
	leading   atomic.Bool
	connected func() bool
}

// exportVoice exports what a person must hear about when the voice line stops:
// the event stream that brings calls in, the leader that rings responders and
// coordinators, and hand-overs that are stored nowhere yet.
func exportVoice(reg *metrics.Registry, connected func() bool, out *outboundStatus, ctrl *ivr.Controller) {
	bit := func(on bool) float64 { return map[bool]float64{true: 1}[on] }
	reg.GaugeFunc("sauti_ivr_events_connected", "1 while this instance receives Asterisk's events, without which no call is served.",
		func() float64 { return bit(connected()) })
	reg.GaugeFunc("sauti_ivr_outbound_ready", "1 while this instance leads outbound calls and receives their events.",
		func() float64 { return bit(out.leading.Load() && out.connected()) })
	reg.GaugeFunc("sauti_ivr_calls_open", "Calls being served.", func() float64 { return float64(ctrl.OpenCalls()) })
	reg.GaugeFunc("sauti_ivr_handovers_unrecorded", "Hand-over escalations not yet stored; a restart would lose them.",
		func() float64 { return float64(ctrl.UnrecordedHandOvers()) })
}

// How often Asterisk's version is read, and how soon again when it did not
// answer.
const (
	versionEvery = time.Hour
	versionRetry = time.Minute
	versionTries = 5 // failed reads in a row before a person is told
)

// watchVersion warns while Asterisk is not a release that Sauti supports, or
// does not tell its version. It never stops the voice line: an old Asterisk
// that answers calls is better than none.
func watchVersion(ctx context.Context, a interface {
	Version(ctx context.Context) (string, error)
}, unsupported *metrics.Gauge, log *slog.Logger) {
	for failed := 0; ; {
		wait := versionEvery
		v, err := a.Version(ctx)
		if err == nil {
			failed = 0
		}
		switch {
		case err != nil:
			wait = versionRetry
			if failed++; failed == versionTries {
				unsupported.Set(1)
				log.Warn("Asterisk does not tell its version", "err", err)
			}
		case ari.Supported(v):
			unsupported.Set(0)
		default:
			unsupported.Set(1)
			log.Warn("Asterisk is not a release that Sauti supports", "version", v, "minimum", ari.MinimumVersion)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

// errOutboundEvents fails readiness on the outbound leader while its event
// stream is down: no outbound call is placed until it reconnects.
var errOutboundEvents = errors.New("outbound ari event stream disconnected on the leader")

// outboundReady is the outbound leader's readiness: its event stream is up
// (instances that do not lead have nothing to check).
func outboundReady(st *outboundStatus) health.Check {
	return func(context.Context) error {
		if st.leading.Load() && !st.connected() {
			return errOutboundEvents
		}
		return nil
	}
}

// adoptLost looks for answered calls again until Asterisk answers or the stream
// ends. The calls that it finds are served for the whole term.
func adoptLost(stream, term context.Context, out ivr.Outbound) {
	for {
		select {
		case <-stream.Done():
			return
		case <-time.After(5 * time.Second):
		}
		if serve, err := out.Adopt(term); err == nil {
			serve(stream)
			return
		}
	}
}

// outboundTerm is the outbound side's leadership term. The leader alone takes
// the outbound application's events, because Asterisk gives an application one
// websocket and a newer connection takes it over (ApplicationReplaced): the
// calls the leader places and the events of their answers then meet in one
// process, which the coordinator line's busy tracking relies on. Calls are
// placed only while that stream is connected — an answer Sauti cannot hear
// would be a one-shot attempt wasted — so the loops stop when it drops and
// start again when it is back. The subscription ends with the term, and the
// term returns only once it has (a later term in this process must not run
// beside a websocket still closing). Calls that an earlier leader left behind
// are found again each time the stream is connected (ADR-0068, ADR-0069).
func outboundTerm(events func(context.Context, func(ari.Event)) error, st *outboundStatus, out ivr.Outbound,
	loops ...func(context.Context) error) func(context.Context) error {
	connected := st.connected
	return func(lctx context.Context) error {
		st.leading.Store(true)
		defer st.leading.Store(false)
		// The next leader owns the bridge calls as soon as this term ends. The
		// loops may take seconds more to stop, and no old timer may hang up on
		// a caller meanwhile.
		forgotten := make(chan struct{})
		stopForget := context.AfterFunc(lctx, func() {
			defer close(forgotten)
			if out.Bridge != nil {
				out.Bridge.Forget()
			}
		})
		// On every exit from the term, once the subscription and the loops
		// have stopped (defers run last-in first-out), the calls' timers
		// stop: the next leader owns the calls' timing.
		defer func() {
			out.Forget()
			if !stopForget() {
				<-forgotten // or it could forget a call of this process's next term
			}
			if out.Bridge != nil {
				out.Bridge.Forget()
				out.Bridge.Wait()
			}
		}()
		var sub sync.WaitGroup
		defer sub.Wait()
		sub.Go(func() {
			handle, finish := out.Lanes(lctx)
			defer finish()
			_ = events(lctx, handle)
		})
		t := time.NewTicker(outboundPoll)
		defer t.Stop()
		for {
			for !connected() {
				select {
				case <-lctx.Done():
					return lctx.Err()
				case <-t.C:
				}
			}
			rctx, stop := context.WithCancel(lctx)
			var wg sync.WaitGroup
			// Before the loops: the coordinator line that a call found here holds
			// must not be rung. Serving the calls holds up nothing.
			if serve, err := out.Adopt(lctx); err == nil {
				wg.Go(func() { serve(rctx) })
			} else {
				wg.Go(func() { adoptLost(rctx, lctx, out) })
			}
			for _, l := range loops {
				wg.Go(func() { _ = l(rctx) })
			}
			if out.Bridge != nil {
				wg.Go(func() { _ = out.Bridge.AdoptLost(lctx, rctx) })
			}
			for connected() && lctx.Err() == nil {
				select {
				case <-lctx.Done():
				case <-t.C:
				}
			}
			stop()
			wg.Wait()
			if err := lctx.Err(); err != nil {
				return err
			}
		}
	}
}
