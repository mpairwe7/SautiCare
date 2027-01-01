package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
	"uuid"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/location"
	"sautihealth.com/sauti/internal/platform/lifecycle"
	"sautihealth.com/sauti/internal/platform/metrics"
)

// Production refuses to start until the key provider exists (P0): the
// worker opens responders' numbers. With Africa's Talking credentials the
// worker sends real SMS; without them, development and tests simulate
// delivery, logging identifiers only.
func TestPickMessenger(t *testing.T) {
	built := false
	real := func() (messenger, error) { built = true; return simMessenger{log: slog.Default()}, nil }
	if _, err := pickMessenger("production", "key", real, metrics.NewRegistry(), slog.Default()); err == nil || built {
		t.Fatal("production accepted")
	}
	if _, err := pickMessenger("dev", "key", real, metrics.NewRegistry(), slog.Default()); err != nil || !built {
		t.Fatalf("credentials given: built=%v %v", built, err)
	}
	var buf bytes.Buffer
	m, err := pickMessenger("dev", "", real, metrics.NewRegistry(), slog.New(slog.NewJSONHandler(&buf, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ref, err := m.Deliver(context.Background(), dispatch.Delivery{AttemptID: uuid.NewV7(), AlertID: uuid.NewV7(),
		IncidentID: uuid.NewV7(), ResponderID: uuid.NewV7(), Role: "vht", Purpose: dispatch.PurposeAlert, Channel: dispatch.ChannelSMS})
	if err != nil || !strings.HasPrefix(ref, "sim-") || !strings.Contains(buf.String(), `"purpose":"alert"`) {
		t.Fatalf("simulated delivery: %q %v %s", ref, err, buf.String())
	}
	if _, err := m.Notify(context.Background(), dispatch.Notice{AttemptID: uuid.NewV7(), IncidentID: uuid.NewV7(), Kind: dispatch.CallerHelperOnTheWay}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Remind(context.Background(), dispatch.Reminder{ResponderID: uuid.NewV7(), Until: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

// Review I8: the leader is not ready when its last successful pass is older
// than the stall limit (a hang, or the database unreachable); a standby
// instance is ready (it is not dispatching, and it can take over).
func TestReadinessFailsWhenTheLeaderStalls(t *testing.T) {
	now := time.Date(2026, 11, 13, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		leading bool
		last    time.Time
		ok      bool
	}{
		{false, time.Time{}, true},
		{true, now.Add(-10 * time.Second), true},
		{true, now.Add(-3 * time.Minute), false},
		{true, time.Time{}, false},
	} {
		if err := dispatchLoopReady(tc.leading, tc.last, now); (err == nil) != tc.ok {
			t.Errorf("leading=%v last=%v: %v", tc.leading, tc.last, err)
		}
	}
}

// CodeRabbit PR #10 (4557205811): the admin listener bounds header reads,
// whole requests, responses (above the 2 s health checks) and idle
// keep-alive connections, wherever SAUTI_ADMIN_ADDR exposes it.
func TestAdminServerBoundsConnections(t *testing.T) {
	s := adminServer("127.0.0.1:0", http.NewServeMux())
	if s.ReadHeaderTimeout <= 0 || s.ReadTimeout <= 0 || s.IdleTimeout <= 0 || s.WriteTimeout <= 2*time.Second {
		t.Fatalf("timeouts: header %v read %v write %v idle %v", s.ReadHeaderTimeout, s.ReadTimeout, s.WriteTimeout, s.IdleTimeout)
	}
}

// CodeRabbit PR #11 (4560453566): with Africa's Talking SMS on, the gazetteer
// read runs before the health endpoints exist; a stalled database fails the
// start after snapshotTimeout instead of holding it until a signal.
func TestTheStartupGazetteerReadIsBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		_, err := gazetteerInForce(t.Context(), func(ctx context.Context) (location.File, error) {
			<-ctx.Done()
			return location.File{}, ctx.Err()
		})
		if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != snapshotTimeout {
			t.Fatalf("stalled read: %v after %v, want the deadline after %v", err, time.Since(start), snapshotTimeout)
		}
		want := location.File{Version: "v1"}
		if got, err := gazetteerInForce(t.Context(), func(context.Context) (location.File, error) { return want, nil }); err != nil || got.Version != "v1" {
			t.Fatalf("read %+v %v", got, err)
		}
	})
}

func scrape(reg *metrics.Registry) string {
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}

// hasSample reports whether the exposition holds this exact sample line; a
// gauge's HELP text may begin with the same words.
func hasSample(body, line string) bool { return slices.Contains(strings.Split(body, "\n"), line) }

// V-01 (EO-7): "no dispatch leader anywhere" must not read as healthy. The
// leader gauge is 1 only while this instance's term runs, and 0 once it
// returns, whatever it returns, so the rule sees no leader or two.
func TestTheLeaderGaugeFollowsTheTerm(t *testing.T) {
	for name, result := range map[string]error{"cancelled": context.Canceled, "failed": errors.New("dispatch loop stopped")} {
		t.Run(name, func(t *testing.T) {
			reg := metrics.NewRegistry()
			g := newDispatchGauges(reg)
			if body := scrape(reg); !hasSample(body, "sauti_dispatch_leader 0") {
				t.Fatalf("a standby:\n%s", body)
			}
			running, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
			go func() {
				done <- lead(t.Context(), g, time.Now, func(context.Context) error { close(running); <-release; return result })
			}()
			<-running
			if body := scrape(reg); !hasSample(body, "sauti_dispatch_leader 1") {
				t.Fatalf("leading:\n%s", body)
			}
			close(release)
			if err := <-done; !errors.Is(err, result) {
				t.Fatalf("lead returned %v, want the term's %v", err, result)
			}
			if body := scrape(reg); !hasSample(body, "sauti_dispatch_leader 0") {
				t.Fatalf("after the term:\n%s", body)
			}
		})
	}
}

// A leader whose every pass fails has no last pass. Its age counts from the
// start of the term, so SautiDispatchPassStale still fires, and a pass of an
// earlier term does not make a new one look stale at once.
func TestThePassAgeCountsFromTheStartOfTheTerm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := metrics.NewRegistry()
		g := newDispatchGauges(reg)
		var last atomic.Pointer[time.Time]
		g.exportPassAge(reg, func() time.Time {
			if at := last.Load(); at != nil {
				return *at
			}
			return time.Time{}
		})
		shows := func(when, want string) {
			t.Helper()
			if body := scrape(reg); !hasSample(body, "sauti_dispatch_last_pass_age_seconds "+want) {
				t.Errorf("%s: want an age of %s s:\n%s", when, want, body)
			}
		}
		for _, term := range []string{"the first term", "a later term"} {
			shows("before "+term, "0")
			ctx, end := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() {
				done <- lead(ctx, g, time.Now, func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
			}()
			synctest.Wait()
			shows("at the start of "+term, "0")
			time.Sleep(3 * time.Minute)
			shows("no pass in "+term, "180")
			passed := time.Now()
			last.Store(&passed)
			time.Sleep(5 * time.Second)
			shows("after a pass in "+term, "5")
			end()
			<-done
			time.Sleep(time.Hour)
		}
		shows("on a standby", "0")
	})
}

// F-20: the term of a loop that hangs ends, even when the loop cannot be
// stopped, and it is counted: the gauges of the next leader look healthy. The
// instance is not ready until the loop has returned.
func TestAStalledLoopEndsTheTerm(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := metrics.NewRegistry()
		g := newDispatchGauges(reg)
		stuck, start := make(chan struct{}), time.Now()
		err := lead(t.Context(), g, func() time.Time { return start }, func(context.Context) error { <-stuck; return nil })
		stalled, ok := errors.AsType[*lifecycle.Stalled](err)
		if took := time.Since(start); !ok || took < stallLimit || took > stallLimit+time.Minute {
			t.Fatalf("the term ended after %v with %v, want a stall soon after %v", took, err, stallLimit)
		}
		if body := scrape(reg); !hasSample(body, "sauti_dispatch_leader 0") || !hasSample(body, "sauti_dispatch_stalls_total 1") {
			t.Fatalf("after the stall:\n%s", body)
		}
		if g.canTakeOver() == nil || !hasSample(scrape(reg), "sauti_dispatch_loop_stuck 1") {
			t.Fatal("ready to take over with the stuck loop still running")
		}
		close(stuck)
		<-stalled.Ended()
		if err := g.canTakeOver(); err != nil || !hasSample(scrape(reg), "sauti_dispatch_loop_stuck 0") {
			t.Fatalf("after the loop has returned: %v", err)
		}
	})
}

type overdueFunc func(context.Context) (time.Duration, error)

func (f overdueFunc) OldestOverdueDispatch(ctx context.Context) (time.Duration, error) { return f(ctx) }

// V-01 (EO-7): a failed read of the overdue wakes no longer freezes the
// overdue gauge silently: the read gauge drops to 0 and the error is
// returned, and the last overdue value is left as it was.
func TestAFailedOverdueReadIsVisible(t *testing.T) {
	reg := metrics.NewRegistry()
	g := newDispatchGauges(reg)
	if err := g.readOverdue(t.Context(), overdueFunc(func(context.Context) (time.Duration, error) { return 42 * time.Second, nil })); err != nil {
		t.Fatal(err)
	}
	if body := scrape(reg); !hasSample(body, "sauti_dispatch_oldest_overdue_seconds 42") || !hasSample(body, "sauti_dispatch_overdue_read_ok 1") {
		t.Fatalf("after a read:\n%s", body)
	}
	down := errors.New("db down")
	if err := g.readOverdue(t.Context(), overdueFunc(func(context.Context) (time.Duration, error) { return 0, down })); !errors.Is(err, down) {
		t.Fatalf("the failed read returned %v", err)
	}
	if body := scrape(reg); !hasSample(body, "sauti_dispatch_oldest_overdue_seconds 42") || !hasSample(body, "sauti_dispatch_overdue_read_ok 0") {
		t.Fatalf("after a failed read:\n%s", body)
	}
}

// F-62: production does not start with texts that reach nobody.
func TestProductionNeedsARealSMSAccount(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	t.Setenv("SAUTI_CONFIG_DIR", "../../config")
	t.Setenv("SAUTI_AT_API_KEY", "")
	if err := run(slog.New(slog.DiscardHandler)); err == nil || !strings.Contains(err.Error(), "production SMS") {
		t.Fatalf("started without an account: %v", err)
	}
	live := map[string]string{"SAUTI_AT_API_KEY": "k", "SAUTI_AT_SENDER_ID": "SAUTI", "SAUTI_AT_SMS_URL": "https://api.africastalking.com", "SAUTI_AT_USERNAME": "sauti"}
	try := func(key, value string) error {
		for k, v := range live {
			t.Setenv(k, v)
		}
		if key != "" {
			t.Setenv(key, value)
		}
		return checkProductionSMS()
	}
	if err := try("", ""); err != nil {
		t.Fatalf("a live account: %v", err)
	}
	for key := range live {
		if err := try(key, " "); err == nil || !strings.Contains(err.Error(), key) {
			t.Errorf("without %s: %v", key, err)
		}
	}
	for key, value := range map[string]string{"SAUTI_AT_USERNAME": "sandbox", "SAUTI_AT_SMS_URL": "https://api.sandbox.africastalking.com"} {
		if err := try(key, value); err == nil {
			t.Errorf("%s=%s accepted", key, value)
		}
	}
}

func TestProductionRefusesPendingProtocolWithoutTheStore(t *testing.T) {
	t.Setenv("SAUTI_ENV", "production")
	t.Setenv("SAUTI_CONFIG_DIR", "../../config")
	for _, key := range []string{"SAUTI_AT_API_KEY", "SAUTI_AT_SENDER_ID", "SAUTI_AT_SMS_URL", "SAUTI_AT_USERNAME"} {
		t.Setenv(key, map[string]string{
			"SAUTI_AT_API_KEY": "k", "SAUTI_AT_SENDER_ID": "SAUTI",
			"SAUTI_AT_SMS_URL": "https://api.africastalking.com", "SAUTI_AT_USERNAME": "sauti",
		}[key])
	}
	t.Setenv("SAUTI_OP_DSN", "")
	err := run(slog.New(slog.DiscardHandler))
	if err == nil || !strings.Contains(err.Error(), "protocol_status") {
		t.Fatalf("expected pending protocol refusal, got %v", err)
	}
}

func TestProductionOpenBaoRefusesBeforeTheStore(t *testing.T) {
	for _, key := range []string{"SAUTI_AT_API_KEY", "SAUTI_AT_SENDER_ID", "SAUTI_AT_SMS_URL", "SAUTI_AT_USERNAME"} {
		t.Setenv(key, map[string]string{
			"SAUTI_AT_API_KEY": "k", "SAUTI_AT_SENDER_ID": "SAUTI",
			"SAUTI_AT_SMS_URL": "https://api.africastalking.com", "SAUTI_AT_USERNAME": "sauti",
		}[key])
	}
	cfg := config.Bundle{ProtocolStatus: "approved"}
	cfg.Screens.InternalError = map[string]string{"en": "Call 0800 100 200"}
	cfg.Tool1.Status = "approved"
	cfg.SMS.Status = "approved"
	cfg.Responder.Status = "approved"
	cfg.Field.Status = "approved"
	cfg.Tool2.Status = "approved"
	cfg.FrontDoor.FreeNumber = "0800 100 200"
	if err := cfg.ProductionReady(); err != nil {
		t.Fatalf("approved fixture: %v", err)
	}
	t.Setenv("SAUTI_OP_DSN", "postgres://op_dispatch@db.example.ug:5432/sauti_operational?sslmode=verify-full")
	err := refuseProduction(cfg)
	if err == nil || !strings.Contains(err.Error(), "OpenBao") {
		t.Fatalf("expected OpenBao refusal, got %v", err)
	}
	t.Setenv("SAUTI_OP_DSN", "postgres://op_dispatch@127.0.0.1:5432/sauti_operational?sslmode=disable")
	err = refuseProduction(cfg)
	if err == nil || !strings.Contains(err.Error(), "verify-full") {
		t.Fatalf("expected TLS refusal, got %v", err)
	}
}

// F-63: a test system with a live account would text real people the
// placeholder wording.
func TestATestSystemCannotTextRealPeople(t *testing.T) {
	t.Setenv("SAUTI_AT_API_KEY", "k")
	for _, c := range []struct {
		url, user string
		ok        bool
	}{
		{"https://api.africastalking.com", "sauti", false},
		{"https://api.africastalking.com", "sandbox", false},
		{"https://api.sandbox.africastalking.com", "sauti", false},
		{"https://api.sandbox.africastalking.com", "sandbox", true},
		{"http://127.0.0.1:8081", "sauti-demo", true},
	} {
		t.Setenv("SAUTI_AT_SMS_URL", c.url)
		t.Setenv("SAUTI_AT_USERNAME", c.user)
		if _, err := smsClient("dev"); (err == nil) != c.ok {
			t.Errorf("%s as %s: %v", c.url, c.user, err)
		}
	}
}
