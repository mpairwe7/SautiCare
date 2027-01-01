package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"sautihealth.com/sauti/internal/intake"
	"sautihealth.com/sauti/internal/platform/africastalking"
	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
)

type recorderFunc func(context.Context, opstore.DeliveryReport) error

func (f recorderFunc) RecordDeliveryReport(ctx context.Context, r opstore.DeliveryReport) error {
	return f(ctx, r)
}

// The provider's delivery report reaches the store with its codes only; a
// report for a message Sauti never sent is acknowledged as unknown.
func TestDeliveryReportBridge(t *testing.T) {
	var got opstore.DeliveryReport
	b := deliveryReports{recorderFunc(func(_ context.Context, r opstore.DeliveryReport) error { got = r; return nil })}
	if err := b.RecordDeliveryReport(context.Background(), africastalking.DeliveryReport{Provider: "at", MessageID: "ATXid_1",
		Status: "Failed", FailureReason: "AbsentSubscriber", Final: true}); err != nil {
		t.Fatal(err)
	}
	if got != (opstore.DeliveryReport{ProviderRef: "ATXid_1", Status: "Failed", FailureReason: "AbsentSubscriber", Final: true}) {
		t.Fatalf("stored %+v", got)
	}
	unknown := deliveryReports{recorderFunc(func(context.Context, opstore.DeliveryReport) error { return opstore.ErrUnknownDelivery })}
	if err := unknown.RecordDeliveryReport(context.Background(), africastalking.DeliveryReport{MessageID: "x", Status: "Success"}); !errors.Is(err, africastalking.ErrUnknownMessage) {
		t.Fatalf("unknown: %v", err)
	}
}

// A deployment that still names a responder code is told so at start:
// dropped quietly, its responders would dial a dead code (ADR-0067).
func TestTheRetiredResponderCodeIsRefused(t *testing.T) {
	t.Setenv("SAUTI_USSD_RESPONDER_CODES", "*384*2#")
	if err := run(slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), "SAUTI_USSD_RESPONDER_CODES is gone") {
		t.Fatalf("started: %v", err)
	}
}

type escalationAgeFunc func(context.Context) (float64, int, error)

func (f escalationAgeFunc) OldestUnacknowledgedEscalation(ctx context.Context) (float64, int, error) {
	return f(ctx)
}

// Tier 3 (F-01): the leader exports how many incidents hold an
// unacknowledged escalation and the age of the oldest; a failed read leaves
// the last values and is reported.
func TestEscalationGaugesExportTheDeadManSignal(t *testing.T) {
	reg := metrics.NewRegistry()
	g := newEscalationGauges(reg)
	if err := g.update(context.Background(), escalationAgeFunc(func(context.Context) (float64, int, error) { return 420, 2, nil })); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	if !strings.Contains(body, "sauti_escalations_unacknowledged 2") || !strings.Contains(body, "sauti_escalation_oldest_unacknowledged_seconds 420") {
		t.Fatalf("metrics:\n%s", body)
	}
	if err := g.update(context.Background(), escalationAgeFunc(func(context.Context) (float64, int, error) { return 0, 0, errors.New("db down") })); err == nil {
		t.Fatal("a failed read was not reported")
	}
}

// Review R4: a former leader does not keep exporting the last values it
// read: when its term ends the gauges go to 0 and the leader gauge to 0, so
// the alert sees which instance exports and never a stale age.
func TestEscalationGaugesResetWhenTheTermEnds(t *testing.T) {
	reg := metrics.NewRegistry()
	g := newEscalationGauges(reg)
	if err := g.update(context.Background(), escalationAgeFunc(func(context.Context) (float64, int, error) { return 420, 2, nil })); err != nil {
		t.Fatal(err)
	}
	scrape := func() string {
		rec := httptest.NewRecorder()
		reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		return rec.Body.String()
	}
	if body := scrape(); !hasSample(body, "sauti_escalation_gauges_leader 1") {
		t.Fatalf("leading:\n%s", body)
	}
	g.reset()
	body := scrape()
	for _, want := range []string{"sauti_escalations_unacknowledged 0", "sauti_escalation_oldest_unacknowledged_seconds 0", "sauti_escalation_gauges_leader 0"} {
		if !strings.Contains(body, want) {
			t.Fatalf("after the term, %q missing:\n%s", want, body)
		}
	}
}

// reportCountFunc adapts a function to reportCounter.
type reportCountFunc func(context.Context, time.Duration) (int, error)

func (f reportCountFunc) MostReportsFromOneNumber(ctx context.Context, within time.Duration) (int, error) {
	return f(ctx, within)
}

// hasSample reports whether the exposition holds this exact sample line; the
// leader gauge's HELP text begins with "1 while", so a substring would match it.
func hasSample(body, line string) bool { return slices.Contains(strings.Split(body, "\n"), line) }

// checkFunc adapts a function to a backstop's check.
type checkFunc func(ctx context.Context, onErr func(error)) error

func (f checkFunc) Run(ctx context.Context, _ time.Duration, onErr func(error)) error {
	return f(ctx, onErr)
}

// brokenStore fails every read of the watchdog and of the sweeper.
type brokenStore struct{ err error }

func (b brokenStore) ListStalledDispatch(context.Context, time.Duration) ([]uuid.UUID, error) {
	return nil, b.err
}
func (b brokenStore) ListOverdueDispatch(context.Context, time.Duration, intake.Overdue, int) ([]intake.Overdue, error) {
	return nil, b.err
}
func (b brokenStore) ListIdle(context.Context, time.Duration) ([]intake.Idle, error) {
	return nil, b.err
}
func (b brokenStore) ListUntoldRed(context.Context, time.Duration) ([]uuid.UUID, error) {
	return nil, b.err
}
func (b brokenStore) CatchUp(context.Context, uuid.UUID) (bool, error) { return false, b.err }
func (b brokenStore) TellOfRed(context.Context, intake.IdleReader, time.Duration) error {
	return b.err
}

// The dispatch watchdog and the abandonment sweeper are the last ones who look
// after an incident. A person must hear of it when their runs fail
// (SautiDispatchWatchdogFailing, SautiAbandonmentSweepFailing), and not of the
// one that the end of a term cuts off.
func TestFailedRunsOfTheBackstopsAreCounted(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for name, c := range map[string]struct {
			err  error
			want string
		}{"healthy": {nil, "0"}, "the store fails": {errors.New("permission denied"), "3"}} {
			reg, store := metrics.NewRegistry(), brokenStore{c.err}
			var logs strings.Builder
			watchdog, sweeper := backstops(reg, slog.New(slog.NewTextHandler(&logs, nil)),
				intake.NewWatchdog(store, nil, time.Minute), intake.NewSweeper(store, nil, store, time.Minute))
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() {
				done <- leaderTerm(ctx, term{gauges: newEscalationGauges(reg), every: sweepEvery, watchdog: watchdog, sweeper: sweeper,
					store: escalationAgeFunc(func(context.Context) (float64, int, error) { return 0, 0, nil }),
					onErr: func(err error) { t.Errorf("gauge read reported %v", err) },
					reports: reportGauge{store: reportCountFunc(func(context.Context, time.Duration) (int, error) { return 0, nil }),
						most: reg.Gauge("sauti_reports_from_one_number", "x"), unread: reg.Gauge("sauti_reports_from_one_number_unread", "x")}})
			}()
			time.Sleep(2*sweepEvery + time.Second) // three runs: at once, and at each interval
			cancel()
			<-done
			synctest.Wait()
			rec := httptest.NewRecorder()
			reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			for metric, logged := range map[string]string{"sauti_dispatch_watchdog_failures_total": "dispatch watchdog failed",
				"sauti_abandonment_sweep_failures_total": "abandonment sweep failed"} {
				if !hasSample(rec.Body.String(), metric+" "+c.want) || strconv.Itoa(strings.Count(logs.String(), logged)) != c.want {
					t.Errorf("%s: want %s %s, and as many lines in the log:\n%s\n%s", name, metric, c.want, rec.Body, &logs)
				}
			}
		}
	})
}

// A run that the end of the term cuts off is not a failure: the next leader
// goes on.
func TestARunCutOffByTheEndOfTheTermIsNotCounted(t *testing.T) {
	reg := metrics.NewRegistry()
	watchdog, _ := backstops(reg, slog.New(slog.DiscardHandler), checkFunc(func(ctx context.Context, onErr func(error)) error {
		onErr(ctx.Err())
		return ctx.Err()
	}), nil)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_ = watchdog.run(ctx, sweepEvery)
	if n, _ := reg.Value("sauti_dispatch_watchdog_failures_total"); n != 0 {
		t.Errorf("%v failures counted at the end of the term", n)
	}
}

// V-01 (EO-1): tier 3 is the leader term's gauge loop. Its test reads what
// /metrics serves: the audit's mutant M3 (the update call removed), a loop
// that is never started, or one that reads once and freezes, leaves no
// signal or a stale one, and fails here. The dispatch watchdog starts with
// the term.
func TestTheLeaderTermExportsTheGauges(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := metrics.NewRegistry()
		scrape := func() string {
			rec := httptest.NewRecorder()
			reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			return rec.Body.String()
		}
		ages, reads := []float64{700, 715}, 0
		store := escalationAgeFunc(func(context.Context) (float64, int, error) {
			age := ages[min(reads, len(ages)-1)]
			reads++
			return age, 2, nil
		})
		counted := 2
		reports := reportCountFunc(func(_ context.Context, within time.Duration) (int, error) {
			if within != time.Hour {
				t.Errorf("counted over %v, want an hour", within)
			}
			counted++
			if counted == 5 {
				return 0, errors.New("db down")
			}
			return counted, nil
		})
		watching := false
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- leaderTerm(ctx, term{store: store, gauges: newEscalationGauges(reg), every: sweepEvery,
				watchdog: backstop{check: checkFunc(func(ctx context.Context, _ func(error)) error { watching = true; <-ctx.Done(); return ctx.Err() })},
				sweeper:  backstop{check: checkFunc(func(ctx context.Context, _ func(error)) error { <-ctx.Done(); return ctx.Err() })},
				reports:  reportGauge{store: reports, most: reg.Gauge("sauti_reports_from_one_number", "x"), unread: reg.Gauge("sauti_reports_from_one_number_unread", "x"), log: slog.New(slog.DiscardHandler)},
				onErr:    func(err error) { t.Errorf("gauge read reported %v", err) }})
		}()
		synctest.Wait()
		body := scrape()
		for _, want := range []string{"sauti_escalation_gauges_leader 1", "sauti_escalations_unacknowledged 2",
			"sauti_escalation_oldest_unacknowledged_seconds 700", "sauti_reports_from_one_number 3"} {
			if !hasSample(body, want) {
				t.Fatalf("leading, %q missing:\n%s", want, body)
			}
		}
		if !watching {
			t.Fatal("the dispatch watchdog did not start with the term")
		}
		time.Sleep(sweepEvery)
		synctest.Wait()
		if body := scrape(); !hasSample(body, "sauti_escalation_oldest_unacknowledged_seconds 715") || !hasSample(body, "sauti_reports_from_one_number 4") {
			t.Fatalf("after one tick the values are not read again (a frozen signal):\n%s", body)
		}
		// A count that cannot be read is no count, and says so until it can.
		for _, want := range [][]string{{"sauti_reports_from_one_number 0", "sauti_reports_from_one_number_unread 1"},
			{"sauti_reports_from_one_number 6", "sauti_reports_from_one_number_unread 0"}} {
			time.Sleep(sweepEvery)
			synctest.Wait()
			if body := scrape(); !hasSample(body, want[0]) || !hasSample(body, want[1]) {
				t.Fatalf("%v missing:\n%s", want, body)
			}
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("the term returned %v, want the sweeper's result", err)
		}
		synctest.Wait()
		if body := scrape(); !hasSample(body, "sauti_escalation_gauges_leader 0") || !hasSample(body, "sauti_reports_from_one_number 0") {
			t.Fatalf("after the term:\n%s", body)
		}
	})
}

// PR #14 review: a read that fails leaves no value looking fresh. The leader
// gauge drops to 0 until a read succeeds again, so the alert on it fires
// while the age cannot be read.
func TestAFailedReadMarksTheGaugesStale(t *testing.T) {
	reg := metrics.NewRegistry()
	g := newEscalationGauges(reg)
	ok := escalationAgeFunc(func(context.Context) (float64, int, error) { return 30, 1, nil })
	if err := g.update(context.Background(), ok); err != nil {
		t.Fatal(err)
	}
	if err := g.update(context.Background(), escalationAgeFunc(func(context.Context) (float64, int, error) { return 0, 0, errors.New("db down") })); err == nil {
		t.Fatal("the failed read was not reported")
	}
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(rec.Body.String(), "sauti_escalation_gauges_leader 0") {
		t.Fatalf("after a failed read:\n%s", rec.Body.String())
	}
}

// CodeRabbit on #19: a read that hangs, even one that ignores its context,
// drops the leader gauge to 0 within gaugeReadTimeout, so the staleness
// alert fires instead of the last age looking fresh; an answer after the
// bound is not taken.
func TestAHungReadMarksTheGaugesStale(t *testing.T) {
	if gaugeReadTimeout >= sweepEvery {
		t.Fatalf("a %s read bound lets reads pile up at a %s interval", gaugeReadTimeout, sweepEvery)
	}
	synctest.Test(t, func(t *testing.T) {
		reg := metrics.NewRegistry()
		g := newEscalationGauges(reg)
		leader := func(v string) bool {
			rec := httptest.NewRecorder()
			reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
			return hasSample(rec.Body.String(), "sauti_escalation_gauges_leader "+v)
		}
		if err := g.update(t.Context(), escalationAgeFunc(func(context.Context) (float64, int, error) { return 30, 1, nil })); err != nil || !leader("1") {
			t.Fatalf("a fresh read: %v", err)
		}
		release := make(chan struct{})
		hung := escalationAgeFunc(func(context.Context) (float64, int, error) { <-release; return 30, 1, nil })
		errc := make(chan error, 1)
		go func() { errc <- g.update(t.Context(), hung) }()
		time.Sleep(gaugeReadTimeout)
		synctest.Wait()
		if !leader("0") {
			t.Error("a read hung for the whole bound still exports leader 1")
		}
		close(release)
		if err := <-errc; err == nil || !leader("0") {
			t.Fatalf("an answer after the bound was taken as fresh: %v", err)
		}
	})
}

// F-34: the texts and the network agree on the code that people dial.
func TestTheCodeInTheTextsIsServed(t *testing.T) {
	t.Setenv("SAUTI_ENV", "dev")
	t.Setenv("SAUTI_CONFIG_DIR", "../../config")
	t.Setenv("SAUTI_USSD_SERVICE_CODES", "*284*77#")
	if err := run(slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), "SAUTI_USSD_SERVICE_CODES") {
		t.Fatalf("started without the code in the texts: %v", err)
	}
	if err := servesNamedCode([]string{"*384*1#", "*284*77#"}, "*284*77#"); err != nil {
		t.Fatal(err)
	}
	if err := servesNamedCode([]string{"*384*1#"}, "*284*77#"); err == nil || !strings.Contains(err.Error(), "*284*77#") {
		t.Fatalf("a code that nobody serves: %v", err)
	}
}

func TestIntakeGWProductionRefusesPendingProtocol(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	t.Setenv("SAUTI_CONFIG_DIR", "../../config")
	t.Setenv("SAUTI_USSD_SERVICE_CODES", "*384*1#")
	t.Setenv("SAUTI_OP_DSN", "")
	err := run(slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), "protocol_status") {
		t.Fatalf("expected pending protocol refusal, got %v", err)
	}
}
