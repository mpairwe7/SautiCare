package consoleapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"

	"sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1/sautiv1connect"
	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/oidc"
)

const maxRateBuckets = 8192

type consoleMetrics struct {
	rpcRequests   *metrics.Counter
	rpcErrors     *metrics.Counter
	activeStreams *metrics.Gauge
	phoneReveals  *metrics.Counter
	authFailures  *metrics.Counter
	rateLimited   *metrics.Counter
	hubSnapshots  *metrics.Counter
	cspReports    *metrics.Counter
}

func newConsoleMetrics(reg *metrics.Registry) *consoleMetrics {
	if reg == nil {
		return nil
	}
	return &consoleMetrics{
		rpcRequests:   reg.Counter("sauti_console_rpc_requests_total", "Total Connect RPC calls handled by console-api."),
		rpcErrors:     reg.Counter("sauti_console_rpc_errors_total", "Total Connect RPC calls returning server/internal errors."),
		activeStreams: reg.Gauge("sauti_console_active_streams", "Active WatchBoard streaming subscribers."),
		phoneReveals:  reg.Counter("sauti_console_phone_reveals_total", "Total authorized RevealCallerPhone attempts."),
		authFailures:  reg.Counter("sauti_console_auth_failures_total", "Total rejected authentication or authorization checks."),
		rateLimited:   reg.Counter("sauti_console_rate_limited_total", "Total HTTP or RPC requests rejected by rate limiters."),
		hubSnapshots:  reg.Counter("sauti_console_hub_snapshots_total", "Total shared BoardHub snapshots built from PostgreSQL."),
		cspReports:    reg.Counter("sauti_console_csp_reports_total", "Total sanitized CSP or Trusted Types reports received."),
	}
}

var roleMatrix = map[string][]oidc.Role{
	sautiv1connect.ConsoleServiceGetBoardSnapshotProcedure:           {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceWatchBoardProcedure:                 {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceGetIncidentProcedure:                {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceFindIncidentProcedure:               {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceGetEMSLinkProcedure:                 {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceListTasksProcedure:                  {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceListControlLogProcedure:             {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceListRevealLogProcedure:              {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceSuspendDispatchProcedure:            {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceResumeDispatchProcedure:             {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceSplitIncidentProcedure:              {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceAcknowledgeEscalationProcedure:      {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceAcknowledgeForwardProcedure:         {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceCloseIncidentProcedure:              {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceGetCaseFormProcedure:                {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceEnterCaseProcedure:                  {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceRevealCallerPhoneProcedure:          {oidc.RoleCoordinator, oidc.RoleDPO},
	sautiv1connect.ConsoleServiceListRespondersProcedure:             {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceGetResponderHistoryProcedure:        {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceSetResponderGatesProcedure:          {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceSetResponderQualificationsProcedure: {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceSetResponderAvailabilityProcedure:   {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceListFollowUpsProcedure:              {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceSetFollowUpConsentProcedure:         {oidc.RoleCoordinator, oidc.RolePI, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceRecordFollowUpAttemptProcedure:      {oidc.RoleCoordinator, oidc.RolePI, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceListDSRsProcedure:                   {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceCreateDSRProcedure:                  {oidc.RoleCoordinator, oidc.RoleDPO},
	sautiv1connect.ConsoleServiceAdvanceDSRProcedure:                 {oidc.RoleCoordinator, oidc.RoleDPO},
	sautiv1connect.ConsoleServiceListBreachesProcedure:               {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceRecordBreachProcedure:               {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceUpdateBreachStageProcedure:          {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceGetGazetteerProcedure:               {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceGetMoHReportProcedure:               {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceGetFinancingSummaryProcedure:        {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector},
}

// CanViewOpsSecurity reports whether role may see console-api authentication,
// rate-limit and phone-reveal counters. Observers see dispatch freshness only.
func CanViewOpsSecurity(role oidc.Role) bool {
	return role == oidc.RoleCoordinator || role == oidc.RoleDPO || role == oidc.RolePI || role == oidc.RoleMedicalDirector
}

// CanViewStudyReports reports whether role may see MoH and financing analytics.
func CanViewStudyReports(role oidc.Role) bool {
	return Authorize(role, sautiv1connect.ConsoleServiceGetMoHReportProcedure)
}

// Authorize checks whether role may invoke procedure. Unknown procedures fail closed.
func Authorize(role oidc.Role, procedure string) bool {
	allowed, ok := roleMatrix[procedure]
	if !ok {
		return false
	}
	return slices.Contains(allowed, role)
}

func requiresStepUp(procedure string) bool {
	return procedure == sautiv1connect.ConsoleServiceRevealCallerPhoneProcedure ||
		procedure == sautiv1connect.ConsoleServiceSuspendDispatchProcedure
}

func authInterceptor(revealLimiter *rateLimiter, stepUpMaxAge time.Duration, m *consoleMetrics, log *slog.Logger) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			if m != nil {
				m.rpcRequests.Add(1)
			}
			p, ok := oidc.FromContext(ctx)
			if !ok {
				if m != nil {
					m.authFailures.Add(1)
				}
				return connect.NewError(connect.CodeUnauthenticated, "authentication required")
			}
			if !Authorize(p.Role, spec.Procedure) {
				if m != nil {
					m.authFailures.Add(1)
				}
				return connect.NewError(connect.CodePermissionDenied, "insufficient role for operation")
			}
			if stepUpMaxAge > 0 && requiresStepUp(spec.Procedure) {
				if p.AuthTime.IsZero() || time.Since(p.AuthTime) > stepUpMaxAge {
					if m != nil {
						m.authFailures.Add(1)
					}
					if info, ok := connect.CallInfoForServerContext(ctx); ok {
						info.ResponseHeader().Set("WWW-Authenticate",
							`Bearer error="insufficient_user_authentication", max_age="`+strconv.Itoa(int(stepUpMaxAge.Seconds()))+`"`)
					}
					return connect.NewError(connect.CodeFailedPrecondition, "step-up authentication required: re-authenticate before performing this sensitive action")
				}
			}
			if spec.Procedure == sautiv1connect.ConsoleServiceRevealCallerPhoneProcedure {
				if revealLimiter != nil && !revealLimiter.allow("reveal:"+p.StaffID.String()) {
					if m != nil {
						m.rateLimited.Add(1)
					}
					return connect.NewError(connect.CodeResourceExhausted, "phone reveal rate limit exceeded")
				}
				if m != nil {
					m.phoneReveals.Add(1)
				}
				if info, ok := connect.CallInfoForServerContext(ctx); ok {
					info.ResponseHeader().Set("Cache-Control", "no-store")
				}
			}
			err := next(ctx, spec, stream)
			if err == nil {
				return nil
			}
			if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
				return connect.NewError(connect.CodeCanceled, "the call was cancelled").WithCause(err)
			}
			if code := connect.CodeOf(err); code == connect.CodeInternal || code == connect.CodeUnavailable || code == connect.CodeUnknown {
				if m != nil {
					m.rpcErrors.Add(1)
				}
				// The browser gets no cause, so the log must have it. The logger adds
				// the request ID.
				log.ErrorContext(ctx, "console call failed", "procedure", spec.Procedure, "code", code.String(), "err", cause(err))
			}
			return err
		}
	}
}

// cause is what an error that the browser sees was made from, or that error if it
// says all there is.
func cause(err error) error {
	if e, ok := errors.AsType[*connect.Error](err); ok && e.Unwrap() != nil {
		return e.Unwrap()
	}
	return err
}

func buildCSP(tileOrigin string) string {
	connectSrc := "'self'"
	if raw := strings.TrimSpace(tileOrigin); raw != "" {
		if u, err := url.Parse(raw); err == nil && (u.Scheme == "https" || u.Scheme == "http") &&
			u.Host != "" && u.Path == "" && u.RawQuery == "" && u.Fragment == "" &&
			!strings.ContainsAny(raw, "; \t\r\n") {
			connectSrc = "'self' " + u.Scheme + "://" + u.Host
		}
	}
	return strings.Join([]string{
		"default-src 'self'",
		"script-src 'self'",
		"style-src 'self'",
		"img-src 'self' data: blob:",
		"font-src 'self'",
		"connect-src " + connectSrc,
		"worker-src 'self' blob:",
		"object-src 'none'",
		"frame-ancestors 'none'",
		"base-uri 'none'",
		"form-action 'self'",
		"report-uri /api/v1/csp-report",
	}, "; ")
}

const trustedTypesReportOnlyCSP = "require-trusted-types-for 'script'; trusted-types default; report-uri /api/v1/csp-report"

func securityHeaders(next http.Handler, csp string, hsts bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=(), bluetooth=(), serial=(), hid=(), midi=(), display-capture=(), browsing-topics=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", csp)
		h.Set("Content-Security-Policy-Report-Only", trustedTypesReportOnlyCSP)
		if hsts {
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		}
		if strings.HasPrefix(r.URL.Path, "/sauti.v1.") || strings.HasPrefix(r.URL.Path, "/auth/") || strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// ParseTrustedProxies parses CIDR blocks or bare IP addresses whose
// X-Forwarded-For and X-Forwarded-Proto headers may be trusted.
func ParseTrustedProxies(entries []string) ([]*net.IPNet, error) {
	nets := make([]*net.IPNet, 0, len(entries))
	for _, raw := range entries {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			_, ipNet, err := net.ParseCIDR(s)
			if err != nil {
				return nil, fmt.Errorf("consoleapi: invalid trusted proxy CIDR %q: %w", s, err)
			}
			nets = append(nets, ipNet)
			continue
		}
		ip := net.ParseIP(s)
		if ip == nil {
			return nil, fmt.Errorf("consoleapi: invalid trusted proxy IP %q", s)
		}
		bits := 128
		if v4 := ip.To4(); v4 != nil {
			ip = v4
			bits = 32
		}
		nets = append(nets, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
	}
	return nets, nil
}

func ipTrusted(ip net.IP, trusted []*net.IPNet) bool {
	if ip == nil || len(trusted) == 0 {
		return false
	}
	for _, n := range trusted {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func isHTTPSRequest(r *http.Request, trusted []*net.IPNet, secureCookies bool) bool {
	if r.TLS != nil || secureCookies {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return ipTrusted(net.ParseIP(host), trusted) && strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}

func csrfOriginCheck(r *http.Request, allowedOrigins []string, trusted []*net.IPNet, secureCookies bool) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	sfs := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
	if sfs == "cross-site" {
		return false
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return sfs != "same-site"
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return false
	}
	httpsReq := isHTTPSRequest(r, trusted, secureCookies)
	if strings.EqualFold(u.Host, r.Host) && (!httpsReq || u.Scheme == "https") {
		return true
	}
	for _, allowed := range allowedOrigins {
		if strings.EqualFold(strings.TrimRight(allowed, "/"), strings.TrimRight(origin, "/")) {
			return true
		}
	}
	return false
}

func clientIP(r *http.Request, trusted []*net.IPNet) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	remoteIP := net.ParseIP(host)
	if ipTrusted(remoteIP, trusted) {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			parts := strings.Split(xff, ",")
			for i := len(parts) - 1; i >= 0; i-- {
				cand := strings.TrimSpace(parts[i])
				if cip := net.ParseIP(cand); cip != nil && !ipTrusted(cip, trusted) {
					return cip.String()
				}
			}
		}
	}
	return host
}

// clientNetwork is what the limits count by: an IPv4 address, or the /64 of an
// IPv6 one. One IPv6 subscriber holds a whole /64, and can take a new address for
// each request.
func clientNetwork(r *http.Request, trusted []*net.IPNet) string {
	host := clientIP(r, trusted)
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	ip = ip.Unmap()
	if ip.Is4() {
		return ip.String()
	}
	return netip.PrefixFrom(ip, 64).Masked().String()
}

type bucket struct {
	tokens float64
	last   time.Time
}

type rateLimiter struct {
	mu      sync.Mutex
	rate    float64
	burst   float64
	buckets map[string]*bucket
	now     func() time.Time
}

func newRateLimiter(perMinute float64, burst float64) *rateLimiter {
	return &rateLimiter{
		rate:    perMinute / 60.0,
		burst:   burst,
		buckets: map[string]*bucket{},
		now:     time.Now,
	}
}

func (l *rateLimiter) allow(key string) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if b, ok := l.buckets[key]; ok {
		elapsed := now.Sub(b.last).Seconds()
		b.tokens = min(l.burst, b.tokens+elapsed*l.rate)
		b.last = now
		if b.tokens < 1 {
			return false
		}
		b.tokens--
		return true
	}
	if len(l.buckets) >= maxRateBuckets {
		cutoff := now.Add(-5 * time.Minute)
		var oldestKey string
		var oldestTime time.Time
		for k, b := range l.buckets {
			if b.last.Before(cutoff) {
				delete(l.buckets, k)
				continue
			}
			if oldestKey == "" || b.last.Before(oldestTime) {
				oldestKey = k
				oldestTime = b.last
			}
		}
		if len(l.buckets) >= maxRateBuckets && oldestKey != "" {
			delete(l.buckets, oldestKey)
		}
	}
	l.buckets[key] = &bucket{tokens: l.burst - 1, last: now}
	return true
}
