// Package metrics is a minimal Prometheus text-format registry (counters,
// gauges and histograms), standard library only. It covers RED duration
// until the OpenTelemetry SDK is adopted with a collector (ADR-0017).
package metrics

import (
	"fmt"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// DefaultLatencyBuckets are seconds, covering USSD's sub-second budget and
// slower console or ASR work. Histogram exposition is cumulative, as
// Prometheus requires.
var DefaultLatencyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 0.8, 1, 2.5, 5, 10}

type kind string

const (
	kindCounter kind = "counter"
	kindGauge   kind = "gauge"
)

type metric struct {
	name, help string
	kind       kind
	bits       atomic.Uint64 // float64 bits
}

func (m *metric) load() float64 { return math.Float64frombits(m.bits.Load()) }

// Counter only goes up.
type Counter struct{ m *metric }

// Add increases the counter by a non-negative amount.
func (c *Counter) Add(v float64) {
	if v < 0 {
		return
	}
	for {
		old := c.m.bits.Load()
		if c.m.bits.CompareAndSwap(old, math.Float64bits(math.Float64frombits(old)+v)) {
			return
		}
	}
}

// Gauge is set to the current value.
type Gauge struct{ m *metric }

// Set stores v.
func (g *Gauge) Set(v float64) { g.m.bits.Store(math.Float64bits(v)) }

// Histogram records a distribution. Observe is safe for concurrent use.
type Histogram struct {
	name, help string
	bounds     []float64
	buckets    []atomic.Uint64
	count      atomic.Uint64
	sumBits    atomic.Uint64
}

// Observe records v. Negative values are ignored.
func (h *Histogram) Observe(v float64) {
	if h == nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return
	}
	h.count.Add(1)
	for {
		old := h.sumBits.Load()
		if h.sumBits.CompareAndSwap(old, math.Float64bits(math.Float64frombits(old)+v)) {
			break
		}
	}
	for i, ub := range h.bounds {
		if v <= ub {
			h.buckets[i].Add(1)
		}
	}
}

// Registry holds metrics and serves them.
type Registry struct {
	mu         sync.Mutex
	metrics    map[string]*metric
	histograms map[string]*Histogram
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{metrics: map[string]*metric{}, histograms: map[string]*Histogram{}}
}

func (r *Registry) taken(name string) bool {
	_, a := r.metrics[name]
	_, b := r.histograms[name]
	return a || b
}

func (r *Registry) add(name, help string, k kind) *metric {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.taken(name) {
		panic(fmt.Sprintf("metrics: duplicate metric %q", name))
	}
	m := &metric{name: name, help: help, kind: k}
	r.metrics[name] = m
	return m
}

// Counter registers a counter.
func (r *Registry) Counter(name, help string) *Counter {
	return &Counter{r.add(name, help, kindCounter)}
}

// Gauge registers a gauge.
func (r *Registry) Gauge(name, help string) *Gauge { return &Gauge{r.add(name, help, kindGauge)} }

// Histogram registers a histogram with DefaultLatencyBuckets.
func (r *Registry) Histogram(name, help string) *Histogram {
	return r.HistogramBuckets(name, help, DefaultLatencyBuckets)
}

// HistogramBuckets registers a histogram with the given upper bounds.
func (r *Registry) HistogramBuckets(name, help string, bounds []float64) *Histogram {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.taken(name) {
		panic(fmt.Sprintf("metrics: duplicate metric %q", name))
	}
	if len(bounds) == 0 {
		bounds = DefaultLatencyBuckets
	}
	cp := append([]float64(nil), bounds...)
	sort.Float64s(cp)
	h := &Histogram{name: name, help: help, bounds: cp, buckets: make([]atomic.Uint64, len(cp))}
	r.histograms[name] = h
	return h
}

// Value returns a counter or gauge sample. Histograms are omitted.
func (r *Registry) Value(name string) (float64, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.metrics[name]
	if !ok {
		return 0, false
	}
	return m.load(), true
}

// Handler serves the Prometheus text exposition format.
func (r *Registry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Snapshot names and metric pointers under the lock; format after.
		r.mu.Lock()
		snap := make([]*metric, 0, len(r.metrics))
		for _, m := range r.metrics {
			snap = append(snap, m)
		}
		hs := make([]*Histogram, 0, len(r.histograms))
		for _, h := range r.histograms {
			hs = append(hs, h)
		}
		r.mu.Unlock()
		sort.Slice(snap, func(i, j int) bool { return snap[i].name < snap[j].name })
		sort.Slice(hs, func(i, j int) bool { return hs[i].name < hs[j].name })
		type named struct {
			name string
			text string
		}
		parts := make([]named, 0, len(snap)+len(hs))
		for _, m := range snap {
			parts = append(parts, named{m.name, fmt.Sprintf("# HELP %s %s\n# TYPE %s %s\n%s %s\n",
				m.name, m.help, m.name, m.kind, m.name, strconv.FormatFloat(m.load(), 'g', -1, 64))})
		}
		for _, h := range hs {
			parts = append(parts, named{h.name, h.exposition()})
		}
		sort.Slice(parts, func(i, j int) bool { return parts[i].name < parts[j].name })
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.text)
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		_, _ = w.Write([]byte(b.String()))
	})
}

func (h *Histogram) exposition() string {
	var b strings.Builder
	fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s histogram\n", h.name, h.help, h.name)
	for i, ub := range h.bounds {
		fmt.Fprintf(&b, "%s_bucket{le=%q} %d\n", h.name, strconv.FormatFloat(ub, 'g', -1, 64), h.buckets[i].Load())
	}
	count := h.count.Load()
	fmt.Fprintf(&b, "%s_bucket{le=%q} %d\n", h.name, "+Inf", count)
	fmt.Fprintf(&b, "%s_sum %s\n", h.name, strconv.FormatFloat(math.Float64frombits(h.sumBits.Load()), 'g', -1, 64))
	fmt.Fprintf(&b, "%s_count %d\n", h.name, count)
	return b.String()
}
