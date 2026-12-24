package obshttp

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"sautihealth.com/sauti/internal/platform/logging"
	"sautihealth.com/sauti/internal/platform/metrics"
)

func TestTraceLineOmitsPathAndRedactsNumbers(t *testing.T) {
	var buf strings.Builder
	prev := slog.Default()
	slog.SetDefault(slog.New(logging.NewHandler(&buf, slog.LevelInfo)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	h := Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}), Options{Service: "test"})
	req := httptest.NewRequest(http.MethodGet, "/v1/ussd/at/secret-token-must-not-be-a-label?phone=0772111222", nil)
	h.ServeHTTP(httptest.NewRecorder(), req)
	got := buf.String()
	if strings.Contains(got, "secret-token-must-not-be-a-label") || strings.Contains(got, "0772111222") {
		t.Fatalf("trace leaked a path token or caller number: %s", got)
	}
	if !strings.Contains(got, "http.trace") || !strings.Contains(got, `"method":"GET"`) {
		t.Fatalf("trace line missing: %s", got)
	}
}

func TestWrapPropagatesTraceparentAndRecordsRED(t *testing.T) {
	reg := metrics.NewRegistry()
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if logging.TraceID(r.Context()) == "" || logging.SpanID(r.Context()) == "" {
			t.Error("correlation IDs missing from context")
		}
		if r.URL.Path == "/fail" {
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	h := Wrap(inner, Options{Registry: reg, Service: "test"})

	req := httptest.NewRequest(http.MethodGet, "/v1/ussd/at/secret-token-must-not-be-a-label", nil)
	req.Header.Set("Traceparent", "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-bbbbbbbbbbbbbbbb-01")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d", rec.Code)
	}
	tp := rec.Header().Get("Traceparent")
	if !strings.HasPrefix(tp, "00-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa-") {
		t.Fatalf("traceparent %q", tp)
	}

	fail := httptest.NewRequest(http.MethodGet, "/fail", nil)
	h.ServeHTTP(httptest.NewRecorder(), fail)

	body := scrape(reg)
	for _, want := range []string{
		"sauti_http_requests_total 2",
		"sauti_http_errors_total 1",
		"sauti_http_request_duration_seconds_count 2",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "secret-token") {
		t.Fatal("metrics leaked a path token")
	}
}

func TestWrapSkipsWatchBoardDuration(t *testing.T) {
	reg := metrics.NewRegistry()
	h := Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}), Options{Registry: reg, Service: "console-api"})
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/sauti.v1.ConsoleService/WatchBoard", nil))
	body := scrape(reg)
	if !strings.Contains(body, "sauti_http_requests_total 1") {
		t.Fatalf("request not counted:\n%s", body)
	}
	if strings.Contains(body, "sauti_http_request_duration_seconds_count 1") {
		t.Fatalf("WatchBoard duration recorded:\n%s", body)
	}
}

func scrape(reg *metrics.Registry) string {
	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	return rec.Body.String()
}
