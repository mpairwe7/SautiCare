// Package obshttp instruments HTTP handlers with RED metrics and W3C Trace
// Context correlation IDs. Labels and logs never carry a request path, query
// or caller identifier: intake paths contain a secret token, and bodies
// contain phone numbers.
package obshttp

import (
	"crypto/rand"
	"encoding/hex"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"log/slog"

	"sautihealth.com/sauti/internal/platform/logging"
	"sautihealth.com/sauti/internal/platform/metrics"
)

const (
	traceparentHeader = "Traceparent"
	requestIDHeader   = "X-Request-Id"
)

// Options configures Wrap.
type Options struct {
	Registry *metrics.Registry
	// Service is a closed process name used only in metric HELP text.
	Service string
}

type instruments struct {
	requests *metrics.Counter
	errors   *metrics.Counter
	inflight *metrics.Gauge
	duration *metrics.Histogram
	n        atomic.Int64
}

func newInstruments(reg *metrics.Registry, service string) *instruments {
	if reg == nil {
		return nil
	}
	if service == "" {
		service = "process"
	}
	return &instruments{
		requests: reg.Counter("sauti_http_requests_total", "HTTP requests handled by "+service+"."),
		errors:   reg.Counter("sauti_http_errors_total", "HTTP requests that returned a 5xx status from "+service+"."),
		inflight: reg.Gauge("sauti_http_inflight", "HTTP requests currently in flight on "+service+"."),
		duration: reg.Histogram("sauti_http_request_duration_seconds", "HTTP request duration in seconds on "+service+"."),
	}
}

// Wrap adds correlation IDs, RED counters and a latency histogram. Long-lived
// WatchBoard streams and static console assets are counted, but their duration
// is not recorded (it would dominate the histogram).
func Wrap(next http.Handler, opt Options) http.Handler {
	inst := newInstruments(opt.Registry, opt.Service)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		traceID, spanID := parseOrNewTrace(r.Header.Get(traceparentHeader))
		ctx := logging.WithIDs(r.Context(), traceID, spanID, traceID)
		r = r.WithContext(ctx)
		w.Header().Set(traceparentHeader, "00-"+traceID+"-"+spanID+"-01")
		w.Header().Set(requestIDHeader, traceID)

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		if inst != nil {
			inst.requests.Add(1)
			inst.inflight.Set(float64(inst.n.Add(1)))
			defer inst.inflight.Set(float64(inst.n.Add(-1)))
		}
		next.ServeHTTP(rec, r)
		// Trace line: method, status, duration and correlation IDs only.
		// The path and query stay out: intake paths carry a secret token
		// and bodies carry phone numbers (hard constraint 5).
		slog.InfoContext(ctx, "http.trace",
			"method", logging.RedactString(r.Method),
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"trace_id", traceID,
			"span_id", spanID,
		)
		if inst != nil {
			if rec.status >= 500 {
				inst.errors.Add(1)
			}
			if observeDuration(r.URL.Path) {
				inst.duration.Observe(time.Since(start).Seconds())
			}
		}
	})
}

func observeDuration(path string) bool {
	if strings.Contains(path, "WatchBoard") {
		return false
	}
	if strings.HasPrefix(path, "/assets/") || path == "/" || strings.HasSuffix(path, ".js") || strings.HasSuffix(path, ".css") {
		return false
	}
	return true
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(code int) {
	if !s.wrote {
		s.status = code
		s.wrote = true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wrote {
		s.wrote = true
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func parseOrNewTrace(raw string) (traceID, spanID string) {
	raw = strings.TrimSpace(raw)
	parts := strings.Split(raw, "-")
	if len(parts) == 4 && parts[0] == "00" && isHex(parts[1], 32) && isHex(parts[2], 16) && parts[1] != strings.Repeat("0", 32) && parts[2] != strings.Repeat("0", 16) {
		return strings.ToLower(parts[1]), newSpanID()
	}
	return newTraceID(), newSpanID()
}

func isHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

func newTraceID() string { return randomHex(16) }
func newSpanID() string  { return randomHex(8) }

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		for i := range b {
			b[i] = byte(i + 1)
		}
	}
	return hex.EncodeToString(b)
}
