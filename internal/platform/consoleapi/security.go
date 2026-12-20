package consoleapi

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"

	"sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1/sautiv1connect"
	"sautihealth.com/sauti/internal/platform/oidc"
)

// Authorize checks whether role may invoke procedure. Unknown procedures fail closed.
var roleMatrix = map[string][]oidc.Role{
	sautiv1connect.ConsoleServiceGetBoardSnapshotProcedure:           {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceWatchBoardProcedure:                 {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceGetIncidentProcedure:                {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceListTasksProcedure:                  {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceListControlLogProcedure:             {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceListRevealLogProcedure:              {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceSuspendDispatchProcedure:            {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceResumeDispatchProcedure:             {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceSplitIncidentProcedure:              {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
	sautiv1connect.ConsoleServiceAcknowledgeEscalationProcedure:      {oidc.RoleCoordinator, oidc.RoleMedicalDirector},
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
	sautiv1connect.ConsoleServiceGetMoHReportProcedure:               {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
	sautiv1connect.ConsoleServiceGetFinancingSummaryProcedure:        {oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver},
}

// Authorize checks whether role may invoke procedure. Unknown procedures fail closed.
func Authorize(role oidc.Role, procedure string) bool {
	allowed, ok := roleMatrix[procedure]
	if !ok {
		return false
	}
	return slices.Contains(allowed, role)
}

func authInterceptor(revealLimiter *rateLimiter) connect.ServerInterceptor {
	return func(next connect.ServerFunc) connect.ServerFunc {
		return func(ctx context.Context, spec connect.Spec, stream connect.ServerStream) error {
			p, ok := oidc.FromContext(ctx)
			if !ok {
				return connect.NewError(connect.CodeUnauthenticated, "authentication required")
			}
			if !Authorize(p.Role, spec.Procedure) {
				return connect.NewError(connect.CodePermissionDenied, "insufficient role for operation")
			}
			if spec.Procedure == sautiv1connect.ConsoleServiceRevealCallerPhoneProcedure {
				if revealLimiter != nil && !revealLimiter.allow("reveal:"+p.StaffID.String()) {
					return connect.NewError(connect.CodeResourceExhausted, "phone reveal rate limit exceeded")
				}
				if info, ok := connect.CallInfoForServerContext(ctx); ok {
					info.ResponseHeader().Set("Cache-Control", "no-store")
				}
			}
			return next(ctx, spec, stream)
		}
	}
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
		"frame-ancestors 'none'",
		"base-uri 'self'",
		"form-action 'self'",
	}, "; ")
}

func securityHeaders(next http.Handler, csp string, hsts bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", csp)
		if hsts {
			h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}
		if strings.HasPrefix(r.URL.Path, "/sauti.v1.") || strings.HasPrefix(r.URL.Path, "/auth/") || strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

func csrfOriginCheck(r *http.Request, allowedOrigins []string) bool {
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
	reqScheme := "http"
	if r.TLS != nil {
		reqScheme = "https"
	}
	if strings.EqualFold(u.Host, r.Host) && (r.TLS == nil || u.Scheme == reqScheme) {
		return true
	}
	for _, allowed := range allowedOrigins {
		if strings.EqualFold(strings.TrimRight(allowed, "/"), strings.TrimRight(origin, "/")) {
			return true
		}
	}
	return false
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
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
	if len(l.buckets) > 4096 {
		cutoff := now.Add(-5 * time.Minute)
		for k, b := range l.buckets {
			if b.last.Before(cutoff) {
				delete(l.buckets, k)
			}
		}
	}
	b, ok := l.buckets[key]
	if !ok {
		l.buckets[key] = &bucket{tokens: l.burst - 1, last: now}
		return true
	}
	elapsed := now.Sub(b.last).Seconds()
	b.tokens = min(l.burst, b.tokens+elapsed*l.rate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
