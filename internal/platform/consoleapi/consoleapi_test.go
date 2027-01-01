package consoleapi

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/consent"
	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/dsr"
	"sautihealth.com/sauti/internal/emslink"
	"sautihealth.com/sauti/internal/financing"
	"sautihealth.com/sauti/internal/followup"
	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/location"
	v1 "sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1"
	"sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1/sautiv1connect"
	"sautihealth.com/sauti/internal/platform/egress"
	"sautihealth.com/sauti/internal/platform/emshttp"
	"sautihealth.com/sauti/internal/platform/metrics"
	"sautihealth.com/sauti/internal/platform/obshttp"
	"sautihealth.com/sauti/internal/platform/oidc"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/reporting"
	"sautihealth.com/sauti/internal/responder"
)

type fakeOpener struct{ plain []byte }

func (f fakeOpener) Open(_ context.Context, _ crypto.Sealed, _ crypto.AAD) ([]byte, error) {
	return f.plain, nil
}

type fakeReporting struct {
	recs []reporting.IncidentRecord
}

func (f fakeReporting) ReportingFacts(_ context.Context, _, _ time.Time) ([]reporting.IncidentRecord, []reporting.ControlEvent, error) {
	return f.recs, nil, nil
}

// emsAt is when the 912 desk was given up on in the fixture.
var emsAt = time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)

type fakeStore struct {
	mu            sync.Mutex
	sessions      map[string]opstore.ConsoleSession
	pending       map[string]opstore.ConsolePendingAuth
	logoutJTIs    map[string]time.Time
	reveals       int
	snapshotCalls int
	cursor        int64
	delErr        error
	putErr        error
	refusedPut    opstore.ConsoleSession
	beforePut     func() // runs before a sign-in is stored
	incID         uuid.UUID
	ref           incident.Reference
	control       opstore.ConsoleDispatchControl
	phonedIn      map[uuid.UUID]uuid.UUID // incident → who entered it
	forwardAcks   map[string]uuid.UUID    // health centre → who recorded its answer
}

func newFakeStore() *fakeStore {
	return &fakeStore{
		sessions:   map[string]opstore.ConsoleSession{},
		pending:    map[string]opstore.ConsolePendingAuth{},
		logoutJTIs: map[string]time.Time{},
		incID:      uuid.NewV7(),
		ref:        "SA-2026-0001",
	}
}

func (f *fakeStore) ConsoleBoardCursor(_ context.Context) (opstore.ConsoleBoardCursor, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return opstore.ConsoleBoardCursor{IncidentCount: f.cursor}, nil
}

func (f *fakeStore) ConsoleBoardSnapshot(_ context.Context, _ bool, _ int) (opstore.ConsoleBoardSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snapshotCalls++
	return opstore.ConsoleBoardSnapshot{
		Cursor:     opstore.ConsoleBoardCursor{IncidentCount: f.cursor},
		Control:    f.control,
		ServerTime: time.Now().UTC(),
		Sequence:   7_000 + f.cursor,
		Counts: opstore.ConsoleTaskCounts{
			ActiveIncidents:   1,
			LocationCallbacks: 1,
			FollowUpsPending:  2,
			DSRsOpen:          3,
			DSRsOverdue:       1,
			BreachesOpen:      4,
			DeskUnanswered:    1,
			DeskWaiting:       2,
		},
		ActiveIncidents: 1,
		Incidents: []opstore.ConsoleIncident{{
			ID: f.incID, Reference: f.ref, Channel: "ussd_at", State: incident.StateDispatching,
			Severity: incident.SevRed, Category: "obstetric", Ward: "w01", Flags: []string{"needs_location_callback"}, T1: time.Now().UTC(),
			EMS: &opstore.ConsoleEMS{DeskCalls: 3, DeskUnansweredAt: &emsAt, DeskCallsStopped: true},
		}},
	}, nil
}

func (f *fakeStore) ConsoleDispatchControl(_ context.Context) (opstore.ConsoleDispatchControl, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.control, nil
}

func (f *fakeStore) ConsoleIncidentDetail(_ context.Context, id uuid.UUID) (opstore.ConsoleIncidentDetail, error) {
	if id != f.incID {
		return opstore.ConsoleIncidentDetail{}, incident.ErrNotFound
	}
	return opstore.ConsoleIncidentDetail{
		Incident: opstore.ConsoleIncident{ID: f.incID, Reference: f.ref, State: incident.StateDispatching, T1: time.Now().UTC()},
	}, nil
}

func (f *fakeStore) ConsoleListControlLog(_ context.Context, _ int) ([]opstore.ConsoleControlEntry, error) {
	return nil, nil
}
func (f *fakeStore) ConsoleListLocationCallbacks(_ context.Context, _ int) ([]opstore.ConsoleLocationCallback, error) {
	return []opstore.ConsoleLocationCallback{{
		IncidentID: f.incID, Reference: f.ref, Severity: incident.SevRed, T1: time.Now().UTC(),
	}}, nil
}
func (f *fakeStore) ConsoleListRevealLog(_ context.Context, _ int) ([]opstore.ConsoleRevealEntry, error) {
	return nil, nil
}
func (f *fakeStore) ConsoleRevealCallerPhone(_ context.Context, id uuid.UUID, number opstore.CallerNumber, reason string, _ uuid.UUID) (opstore.ConsoleRevealedPhone, error) {
	if id != f.incID || reason == "" {
		return opstore.ConsoleRevealedPhone{}, incident.ErrNotFound
	}
	f.mu.Lock()
	f.reveals++
	f.mu.Unlock()
	return opstore.ConsoleRevealedPhone{
		Contact:    incident.SealedContact{Sealed: crypto.Sealed{Ciphertext: []byte("ct"), KeyID: "dev:1"}, AAD: crypto.AAD{Table: string(number)}},
		RevealedAt: time.Now().UTC(),
	}, nil
}
func (f *fakeStore) ConsoleFindIncident(_ context.Context, ref incident.Reference) (uuid.UUID, bool, error) {
	return f.incID, ref == f.ref, nil
}
func (f *fakeStore) ConsoleAcknowledgeForward(_ context.Context, id uuid.UUID, facility string, staff uuid.UUID) (bool, error) {
	if id != f.incID {
		return false, incident.ErrNotFound
	}
	if _, ok := f.forwardAcks[facility]; ok {
		return false, nil
	}
	if f.forwardAcks == nil {
		f.forwardAcks = map[string]uuid.UUID{}
	}
	f.forwardAcks[facility] = staff
	return true, nil
}
func (f *fakeStore) ConsoleAcknowledgeEscalation(_ context.Context, _ uuid.UUID, _ int64, _ uuid.UUID) error {
	return nil
}
func (f *fakeStore) ConsoleCloseIncident(_ context.Context, _ uuid.UUID, _ string, _ uuid.UUID) (string, error) {
	return "closed", nil
}
func (f *fakeStore) ConsoleRecordPhonedIn(_ context.Context, id, staff uuid.UUID) error {
	f.phonedIn = map[uuid.UUID]uuid.UUID{id: staff}
	return nil
}
func (f *fakeStore) ConsoleListResponders(_ context.Context) ([]responder.Responder, error) {
	return nil, nil
}
func (f *fakeStore) ConsoleGetResponderByID(_ context.Context, id uuid.UUID) (responder.Responder, error) {
	return responder.Responder{ID: id, Role: responder.RoleVHT, Status: responder.StatusActive}, nil
}
func (f *fakeStore) ConsoleSetResponderGates(_ context.Context, _ uuid.UUID, _ responder.Gates, _ uuid.UUID) error {
	return nil
}
func (f *fakeStore) ConsoleSetResponderQualifications(_ context.Context, _ uuid.UUID, _ responder.Qualifications, _ uuid.UUID) error {
	return nil
}
func (f *fakeStore) ConsoleSetResponderAvailability(_ context.Context, _ uuid.UUID, _ bool, _ uuid.UUID) (responder.Period, error) {
	return responder.Period{}, nil
}
func (f *fakeStore) ConsoleSplitIncidentChecked(_ context.Context, _, _ uuid.UUID, _ int64, _ uuid.UUID) error {
	return nil
}
func (f *fakeStore) ConsoleListFollowUps(_ context.Context, _ int) ([]opstore.ConsoleFollowUp, error) {
	return []opstore.ConsoleFollowUp{{IncidentID: f.incID, Reference: f.ref, Status: followup.StatusQueued}}, nil
}
func (f *fakeStore) ConsoleSetFollowUpConsent(_ context.Context, id uuid.UUID, cs consent.Status, _ consent.WaiverReason, staff uuid.UUID) (opstore.ConsoleFollowUp, error) {
	return opstore.ConsoleFollowUp{IncidentID: id, ConsentStatus: cs, Status: followup.StatusQueued, UpdatedBy: staff, UpdatedAt: time.Now().UTC()}, nil
}
func (f *fakeStore) ConsoleRecordFollowUpAttempt(_ context.Context, id uuid.UUID, _ followup.AttemptOutcome, _ string, staff uuid.UUID) (opstore.ConsoleFollowUp, error) {
	return opstore.ConsoleFollowUp{IncidentID: id, Status: followup.StatusQueued, AttemptCount: 1, UpdatedBy: staff, UpdatedAt: time.Now().UTC()}, nil
}
func (f *fakeStore) ConsoleListDSRs(_ context.Context, _ int) ([]opstore.ConsoleDSR, error) {
	return []opstore.ConsoleDSR{{ID: uuid.NewV7(), RequestType: dsr.TypeAccess, Status: dsr.StatusReceived, SubjectRef: "S1"}}, nil
}
func (f *fakeStore) ConsoleCreateDSR(_ context.Context, rt dsr.RequestType, _ *uuid.UUID, ref string, staff uuid.UUID) (opstore.ConsoleDSR, error) {
	now := time.Now().UTC()
	return opstore.ConsoleDSR{ID: uuid.NewV7(), RequestType: rt, Status: dsr.StatusReceived, SubjectRef: ref, ReceivedAt: now, DueAt: dsr.DueAt(now), StaffID: staff, UpdatedAt: now}, nil
}
func (f *fakeStore) ConsoleAdvanceDSR(_ context.Context, id uuid.UUID, st dsr.Status, _ string, staff uuid.UUID) (opstore.ConsoleDSR, error) {
	return opstore.ConsoleDSR{ID: id, Status: st, StaffID: staff, UpdatedAt: time.Now().UTC()}, nil
}
func (f *fakeStore) ConsoleListBreaches(_ context.Context, _ int) ([]opstore.ConsoleBreach, error) {
	return []opstore.ConsoleBreach{{ID: uuid.NewV7(), SummaryCode: "BR-1", Severity: dsr.SeverityHigh, Status: dsr.BreachOpen}}, nil
}
func (f *fakeStore) ConsoleRecordBreach(_ context.Context, code string, sev dsr.BreachSeverity, staff uuid.UUID) (opstore.ConsoleBreach, error) {
	now := time.Now().UTC()
	tm := dsr.ComputeBreachTimers(now)
	return opstore.ConsoleBreach{ID: uuid.NewV7(), SummaryCode: code, Severity: sev, Status: dsr.BreachOpen, DetectedAt: now, Due24h: tm.Due24h, Due48h: tm.Due48h, Due72h: tm.Due72h, Due7d: tm.Due7d, OwnerStaffID: staff, UpdatedAt: now}, nil
}
func (f *fakeStore) ConsoleUpdateBreachStage(_ context.Context, id uuid.UUID, st dsr.BreachStatus, form7 string, dir dsr.SubjectNoticeDirective, staff uuid.UUID) (opstore.ConsoleBreach, error) {
	return opstore.ConsoleBreach{
		ID: id, Status: st, PDPOForm7Ref: form7, SubjectNoticeDirective: dir,
		OwnerStaffID: staff, UpdatedAt: time.Now().UTC(),
	}, nil
}
func (f *fakeStore) ConsoleUpsertSession(_ context.Context, hash []byte, sess opstore.ConsoleSession) error {
	if f.putErr != nil {
		f.refusedPut = sess
		return f.putErr
	}
	f.mu.Lock()
	f.sessions[string(hash)] = sess
	f.mu.Unlock()
	return nil
}
func (f *fakeStore) ConsoleLookupSession(_ context.Context, hash []byte, _ bool, _ time.Duration) (opstore.ConsoleSession, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.sessions[string(hash)]
	return s, ok, nil
}
func (f *fakeStore) ConsoleDeleteSession(_ context.Context, hash []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.delErr != nil {
		return f.delErr
	}
	delete(f.sessions, string(hash))
	return nil
}
func (f *fakeStore) ConsoleRevokeSessionsBySID(_ context.Context, sid string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for k, s := range f.sessions {
		if s.SID == sid {
			delete(f.sessions, k)
			n++
		}
	}
	return n, nil
}
func (f *fakeStore) ConsoleRevokeSessionsBySubject(_ context.Context, subject string) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for k, s := range f.sessions {
		if s.Subject == subject {
			delete(f.sessions, k)
			n++
		}
	}
	return n, nil
}
func (f *fakeStore) ConsolePutPendingAuth(_ context.Context, stateHash []byte, pa opstore.ConsolePendingAuth, maxRows int32) error {
	if f.beforePut != nil {
		f.beforePut()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.pending) >= int(maxRows) {
		return opstore.ErrTooManyPendingAuths
	}
	f.pending[string(stateHash)] = pa
	return nil
}
func (f *fakeStore) ConsoleConsumePendingAuth(_ context.Context, stateHash []byte) (opstore.ConsolePendingAuth, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	pa, ok := f.pending[string(stateHash)]
	delete(f.pending, string(stateHash))
	return pa, ok, nil
}
func (f *fakeStore) ConsoleOpenPendingAuths(_ context.Context, stateHashes [][]byte) ([][]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(stateHashes), func(h []byte) bool {
		_, ok := f.pending[string(h)]
		return !ok
	}), nil
}
func (f *fakeStore) ConsoleApplyBackchannelLogout(_ context.Context, issuer, jti, sid, subject string, expiresAt time.Time) (bool, int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	key := issuer + "\x00" + jti
	now := time.Now().UTC()
	if exp, ok := f.logoutJTIs[key]; ok && exp.After(now) {
		return false, 0, nil
	}
	f.logoutJTIs[key] = expiresAt
	n := 0
	for k, s := range f.sessions {
		if (sid != "" && s.SID == sid) || (sid == "" && subject != "" && s.Subject == subject) {
			delete(f.sessions, k)
			n++
		}
	}
	return true, n, nil
}
func (f *fakeStore) ConsoleGazetteerSnapshot(_ context.Context) (opstore.ConsoleGazetteer, error) {
	return opstore.ConsoleGazetteer{Version: "test-v1", Status: "placeholder"}, nil
}

// DecideDispatch keeps the rule of op.decide_dispatch.
func (f *fakeStore) DecideDispatch(_ context.Context, suspend bool, reason string, staff uuid.UUID, seen dispatch.Control) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.control.ChangedAt.Equal(seen.At) || f.control.Suspended == suspend {
		return false, nil
	}
	f.control = opstore.ConsoleDispatchControl{Suspended: suspend, Reason: reason, StaffID: &staff, ChangedAt: time.Now().UTC()}
	return true, nil
}
func (f *fakeStore) AlertHistoryFor(_ context.Context, _ uuid.UUID, _ int) ([]dispatch.AlertHistory, error) {
	return nil, nil
}

func loginCookie(t *testing.T, baseURL, role string) *http.Cookie {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"role": role})
	req, _ := http.NewRequest(http.MethodPost, baseURL+"/auth/dev-login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dev-login status %d", resp.StatusCode)
	}
	for _, c := range resp.Cookies() {
		if strings.HasSuffix(c.Name, "sauti_session") {
			return c
		}
	}
	t.Fatal("missing session cookie")
	return nil
}

func TestConsoleAPISecurityRBACRevealAndStream(t *testing.T) {
	st := newFakeStore()
	da, err := oidc.NewDevAuthenticator("test")
	if err != nil {
		t.Fatal(err)
	}
	rates := financing.CostRates{
		Currency: "UGX", UGXPerUSD: 3700, ResponderPayoutUGX: map[string]int64{"vht": 5000, "transporter": 10000},
	}
	reg := metrics.NewRegistry()
	h, err := NewHandler(ServerConfig{
		Store:                st,
		ReportingStore:       fakeReporting{},
		PhoneOpener:          fakeOpener{plain: []byte("+256772111222")},
		DevAuth:              da,
		Metrics:              reg,
		Gazetteer:            location.File{Version: "test-v1"},
		CostRates:            rates,
		HasCostRates:         true,
		StreamPollInterval:   15 * time.Millisecond,
		StreamKeepAlive:      200 * time.Millisecond,
		SessionCheckInterval: 20 * time.Millisecond,
		Environment:          "dev",
		StartGates: config.StartGates{
			ProtocolStatus: "pending",
			GatedFlagsOn:   []string{},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	unauthReq, _ := http.NewRequest(http.MethodPost, srv.URL+sautiv1connect.ConsoleServiceGetBoardSnapshotProcedure, strings.NewReader("{}"))
	unauthReq.Header.Set("Content-Type", "application/json")
	unauthResp, err := http.DefaultClient.Do(unauthReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = unauthResp.Body.Close()
	if unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", unauthResp.StatusCode)
	}
	csp := unauthResp.Header.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "object-src 'none'") || !strings.Contains(csp, "base-uri 'none'") {
		t.Fatalf("missing strict CSP header: %q", csp)
	}
	if got := unauthResp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Fatalf("expected X-Content-Type-Options: nosniff, got %q", got)
	}
	if !strings.Contains(unauthResp.Header.Get("Content-Security-Policy-Report-Only"), "require-trusted-types-for 'script'") {
		t.Fatalf("missing Trusted Types report-only header: %q", unauthResp.Header.Get("Content-Security-Policy-Report-Only"))
	}

	csrfReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/dev-login", strings.NewReader(`{"role":"coordinator"}`))
	csrfReq.Header.Set("Origin", "https://evil.example")
	csrfResp, err := http.DefaultClient.Do(csrfReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = csrfResp.Body.Close()
	if csrfResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 CSRF rejection, got %d", csrfResp.StatusCode)
	}

	obsCookie := loginCookie(t, srv.URL, "readonly_observer")
	obsClient := sautiv1connect.NewConsoleServiceClient(connect.NewClient(
		connecthttp.NewTransport(&http.Client{Transport: cookieRT{cookie: obsCookie}}, srv.URL, connecthttp.WithProtoJSON()),
	))
	if _, err := obsClient.RevealCallerPhone(context.Background(), &v1.RevealCallerPhoneRequest{
		IncidentId: st.incID.String(), Reason: v1.RevealReason_REVEAL_REASON_CALLBACK,
	}); err == nil {
		t.Fatal("readonly_observer must not reveal phone")
	} else {
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodePermissionDenied {
			t.Fatalf("expected PermissionDenied, got %v", err)
		}
	}
	if _, err := obsClient.SuspendDispatch(context.Background(), &v1.SuspendDispatchRequest{Reason: "test"}); err == nil {
		t.Fatal("readonly_observer must not suspend dispatch")
	} else {
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodePermissionDenied {
			t.Fatalf("expected PermissionDenied for SuspendDispatch, got %v", err)
		}
	}
	if _, err := obsClient.ListRevealLog(context.Background(), &v1.ListRevealLogRequest{Limit: 10}); err == nil {
		t.Fatal("readonly_observer must not list reveal log")
	} else {
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodePermissionDenied {
			t.Fatalf("expected PermissionDenied for ListRevealLog, got %v", err)
		}
	}
	if _, err := obsClient.ListFollowUps(context.Background(), &v1.ListFollowUpsRequest{}); err == nil {
		t.Fatal("readonly_observer must not list follow-ups")
	} else {
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodePermissionDenied {
			t.Fatalf("expected PermissionDenied for ListFollowUps, got %v", err)
		}
	}
	obsTasks, err := obsClient.ListTasks(context.Background(), &v1.ListTasksRequest{})
	if err != nil {
		t.Fatalf("readonly_observer ListTasks failed: %v", err)
	}
	if len(obsTasks.GetFollowUps()) != 0 || len(obsTasks.GetDsrs()) != 0 || len(obsTasks.GetBreaches()) != 0 {
		t.Fatalf("readonly_observer received unauthorized task queues: %+v", obsTasks)
	}
	obsSnap, err := obsClient.GetBoardSnapshot(context.Background(), &v1.GetBoardSnapshotRequest{})
	if err != nil {
		t.Fatalf("readonly_observer GetBoardSnapshot failed: %v", err)
	}
	if obsSnap.GetSnapshot().GetTaskCounts().GetFollowUpsPending() != 0 ||
		obsSnap.GetSnapshot().GetTaskCounts().GetDsrsOpen() != 0 ||
		obsSnap.GetSnapshot().GetTaskCounts().GetBreachesOpen() != 0 {
		t.Fatalf("readonly_observer leaked unauthorized task counts: %+v", obsSnap.GetSnapshot().GetTaskCounts())
	}
	if c, e := obsSnap.GetSnapshot().GetTaskCounts(), obsSnap.GetSnapshot().GetIncidents()[0].GetEms(); c.GetDeskUnanswered() != 1 || c.GetDeskWaiting() != 2 ||
		e.GetDeskCalls() != 3 || !e.GetDeskUnansweredAt().AsTime().Equal(emsAt) || !e.GetDeskCallsStopped() || e.DeskConfirmedAt != nil || e.AmbulanceAskedAt != nil {
		t.Fatalf("calls to 912: counts %+v, incident %+v", c, e)
	}
	if _, err := obsClient.GetMoHReport(context.Background(), &v1.GetMoHReportRequest{FiscalYear: "FY2026/27"}); err == nil {
		t.Fatal("readonly_observer must not read MoH study reports")
	} else {
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodePermissionDenied {
			t.Fatalf("expected PermissionDenied for GetMoHReport, got %v", err)
		}
	}
	obsOps, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/ops/snapshot", nil)
	if err != nil {
		t.Fatal(err)
	}
	obsOps.AddCookie(obsCookie)
	obsOpsResp, err := http.DefaultClient.Do(obsOps)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = obsOpsResp.Body.Close() }()
	if obsOpsResp.StatusCode != http.StatusOK {
		t.Fatalf("observer ops snapshot status %d", obsOpsResp.StatusCode)
	}
	var obsOpsBody map[string]any
	if err := json.NewDecoder(obsOpsResp.Body).Decode(&obsOpsBody); err != nil {
		t.Fatal(err)
	}
	if _, leaked := obsOpsBody["security"]; leaked {
		t.Fatal("readonly_observer ops snapshot leaked security counters")
	}
	if obsOpsBody["modelled_health_impact"] != false || obsOpsBody["observed_only"] != true {
		t.Fatalf("ops snapshot must stay observed-only: %+v", obsOpsBody)
	}
	if obsOpsBody["environment"] != "dev" || obsOpsBody["protocol_status"] != "pending" ||
		obsOpsBody["production_ready"] != false || obsOpsBody["speech_assist"] != false ||
		obsOpsBody["laboratory"] != true {
		t.Fatalf("ops snapshot must show laboratory start gates: %+v", obsOpsBody)
	}
	if flags, ok := obsOpsBody["gated_flags_on"].([]any); !ok || len(flags) != 0 {
		t.Fatalf("ops snapshot gated_flags_on = %#v", obsOpsBody["gated_flags_on"])
	}
	piCookie := loginCookie(t, srv.URL, "pi")
	piClient := sautiv1connect.NewConsoleServiceClient(connect.NewClient(
		connecthttp.NewTransport(&http.Client{Transport: cookieRT{cookie: piCookie}}, srv.URL, connecthttp.WithProtoJSON()),
	))
	piTasks, err := piClient.ListTasks(context.Background(), &v1.ListTasksRequest{})
	if err != nil || len(piTasks.GetBreaches()) != 0 || len(piTasks.GetFollowUps()) != 1 {
		t.Fatalf("pi ListTasks authorization mismatch: %+v err=%v", piTasks, err)
	}
	piSnap, err := piClient.GetBoardSnapshot(context.Background(), &v1.GetBoardSnapshotRequest{})
	if err != nil || piSnap.GetSnapshot().GetTaskCounts().GetBreachesOpen() != 0 || piSnap.GetSnapshot().GetTaskCounts().GetFollowUpsPending() != 2 {
		t.Fatalf("pi BoardSnapshot task counts mismatch: %+v err=%v", piSnap.GetSnapshot().GetTaskCounts(), err)
	}
	if _, err := piClient.ListBreaches(context.Background(), &v1.ListBreachesRequest{}); err == nil {
		t.Fatal("pi must not list breaches")
	} else {
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodePermissionDenied {
			t.Fatalf("expected PermissionDenied for pi ListBreaches, got %v", err)
		}
	}
	if _, err := piClient.RevealCallerPhone(context.Background(), &v1.RevealCallerPhoneRequest{
		IncidentId: st.incID.String(), Reason: v1.RevealReason_REVEAL_REASON_CALLBACK,
	}); err == nil {
		t.Fatal("pi must not reveal phone")
	} else {
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodePermissionDenied {
			t.Fatalf("expected PermissionDenied for pi RevealCallerPhone, got %v", err)
		}
	}

	coordCookie := loginCookie(t, srv.URL, "coordinator")
	coordHTTP := &http.Client{Transport: cookieRT{cookie: coordCookie}}
	coordClient := sautiv1connect.NewConsoleServiceClient(connect.NewClient(
		connecthttp.NewTransport(coordHTTP, srv.URL, connecthttp.WithProtoJSON()),
	))
	snapRes, err := coordClient.GetBoardSnapshot(context.Background(), &v1.GetBoardSnapshotRequest{})
	if err != nil {
		t.Fatalf("GetBoardSnapshot failed: %v", err)
	}
	if len(snapRes.GetSnapshot().GetIncidents()) != 1 || snapRes.GetSnapshot().GetTool4Status() != "pending" ||
		snapRes.GetSnapshot().GetCapabilityAwareForwarding() || snapRes.GetSnapshot().GetTaskCounts().GetLocationCallbacks() != 1 {
		t.Fatalf("unexpected snapshot: %+v", snapRes.GetSnapshot())
	}
	tasksRes, err := coordClient.ListTasks(context.Background(), &v1.ListTasksRequest{})
	if err != nil || len(tasksRes.GetLocationCallbacks()) != 1 {
		t.Fatalf("expected 1 location callback task, got %+v err=%v", tasksRes, err)
	}

	revRes, err := coordClient.RevealCallerPhone(context.Background(), &v1.RevealCallerPhoneRequest{
		IncidentId: st.incID.String(), Reason: v1.RevealReason_REVEAL_REASON_CALLBACK,
	})
	if err != nil || revRes.GetPhoneE164() != "+256772111222" || revRes.GetTtlSeconds() != 60 {
		t.Fatalf("RevealCallerPhone failed: res=%+v err=%v", revRes, err)
	}
	if st.reveals != 1 {
		t.Fatalf("expected 1 reveal audit call, got %d", st.reveals)
	}
	if _, err := obsClient.CloseIncident(context.Background(), &v1.CloseIncidentRequest{IncidentId: st.incID.String()}); err == nil {
		t.Fatal("readonly_observer must not close an incident")
	} else {
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodePermissionDenied {
			t.Fatalf("expected PermissionDenied for CloseIncident, got %v", err)
		}
	}
	if closed, err := coordClient.CloseIncident(context.Background(), &v1.CloseIncidentRequest{
		IncidentId: st.incID.String(), Reason: "coordinator_closed",
	}); err != nil || closed.GetState() != "closed" {
		t.Fatalf("coordinator CloseIncident failed: %+v err=%v", closed, err)
	}

	sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	stream, err := coordClient.WatchBoard(sctx, &v1.WatchBoardRequest{})
	if err != nil {
		t.Fatalf("WatchBoard open failed: %v", err)
	}
	defer func() { _ = stream.Close() }()
	first, err := stream.Receive()
	if err != nil || first.GetSnapshot().GetSequence() < 7_000 {
		t.Fatalf("WatchBoard first frame failed: %v", err)
	}
	st.mu.Lock()
	st.cursor++
	st.mu.Unlock()
	second, err := stream.Receive()
	if err != nil || second.GetSnapshot().GetSequence() <= first.GetSnapshot().GetSequence() {
		t.Fatalf("WatchBoard update frame failed: %v", err)
	}

	st.mu.Lock()
	st.delErr = errors.New("db unavailable")
	st.mu.Unlock()
	failLogoutReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/logout", nil)
	failLogoutReq.AddCookie(coordCookie)
	failLogoutResp, err := http.DefaultClient.Do(failLogoutReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = failLogoutResp.Body.Close()
	if failLogoutResp.StatusCode != http.StatusServiceUnavailable || len(failLogoutResp.Cookies()) != 0 {
		t.Fatalf("failed logout must return 503 without clearing cookie, got %d cookies=%d", failLogoutResp.StatusCode, len(failLogoutResp.Cookies()))
	}
	st.mu.Lock()
	st.delErr = nil
	st.mu.Unlock()

	logoutReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/logout", nil)
	logoutReq.AddCookie(coordCookie)
	logoutResp, err := http.DefaultClient.Do(logoutReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = logoutResp.Body.Close()
	// The board ends without an error, because the browser may hold a new session.
	// This one does not, and opens no other.
	if _, err = stream.Receive(); !errors.Is(err, io.EOF) {
		t.Fatalf("expected WatchBoard to end after logout, got %v", err)
	}
	again, err := coordClient.WatchBoard(context.Background(), &v1.WatchBoardRequest{})
	if err == nil {
		_, err = again.Receive()
	}
	if connect.CodeOf(err) != connect.CodeUnauthenticated {
		t.Fatalf("expected WatchBoard Unauthenticated after logout, got %v", err)
	}

	coordCookie2 := loginCookie(t, srv.URL, "coordinator")
	coordClient2 := sautiv1connect.NewConsoleServiceClient(connect.NewClient(
		connecthttp.NewTransport(&http.Client{Transport: cookieRT{cookie: coordCookie2}}, srv.URL, connecthttp.WithProtoJSON()),
	))
	repRes, err := coordClient2.GetMoHReport(context.Background(), &v1.GetMoHReportRequest{FiscalYear: "FY2026/27"})
	if err != nil || !repRes.GetObservedOnly() || repRes.GetOutcomesAvailable() {
		t.Fatalf("GetMoHReport unexpected: %+v err=%v", repRes, err)
	}
	if !strings.Contains(repRes.GetDisclaimer(), "Laboratory analytics") || !strings.Contains(repRes.GetDisclaimer(), "Protocol pending") {
		t.Fatalf("GetMoHReport disclaimer missing laboratory start gates: %q", repRes.GetDisclaimer())
	}
	coordOps, err := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/ops/snapshot", nil)
	if err != nil {
		t.Fatal(err)
	}
	coordOps.AddCookie(coordCookie2)
	coordOpsResp, err := http.DefaultClient.Do(coordOps)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = coordOpsResp.Body.Close() }()
	var coordOpsBody map[string]any
	if err := json.NewDecoder(coordOpsResp.Body).Decode(&coordOpsBody); err != nil {
		t.Fatal(err)
	}
	if _, ok := coordOpsBody["security"]; !ok {
		t.Fatalf("coordinator ops snapshot missing security counters: %+v", coordOpsBody)
	}
	csvReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v1/reports/moh-sp2.csv?fy=FY2026/27", nil)
	csvReq.AddCookie(coordCookie2)
	csvResp, err := http.DefaultClient.Do(csvReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = csvResp.Body.Close()
	if csvResp.StatusCode != http.StatusOK || !strings.HasPrefix(csvResp.Header.Get("Content-Type"), "text/csv") {
		t.Fatalf("CSV endpoint unexpected: status=%d ct=%q", csvResp.StatusCode, csvResp.Header.Get("Content-Type"))
	}

	cspReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/api/v1/csp-report",
		strings.NewReader(`{"csp-report":{"effective-directive":"require-trusted-types-for","disposition":"report"}}`))
	cspReq.Header.Set("Content-Type", "application/csp-report")
	cspResp, err := http.DefaultClient.Do(cspReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = cspResp.Body.Close()
	if cspResp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 from /api/v1/csp-report, got %d", cspResp.StatusCode)
	}
	mRec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(mRec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	mBody := mRec.Body.String()
	for _, wantMetric := range []string{
		"sauti_console_rpc_requests_total",
		"sauti_console_phone_reveals_total 1",
		"sauti_console_hub_snapshots_total",
		"sauti_console_csp_reports_total 1",
	} {
		if !strings.Contains(mBody, wantMetric) {
			t.Fatalf("metrics output missing %q:\n%s", wantMetric, mBody)
		}
	}
}

type cookieRT struct{ cookie *http.Cookie }

func (c cookieRT) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.AddCookie(c.cookie)
	return http.DefaultTransport.RoundTrip(clone)
}

func TestOIDCCallbackRejectsMissingTxBindingCookie(t *testing.T) {
	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(oidc.Discovery{
			Issuer:                idp.URL,
			AuthorizationEndpoint: idp.URL + "/auth",
			TokenEndpoint:         idp.URL + "/token",
			JWKSURI:               idp.URL + "/jwks",
		})
	}))
	defer idp.Close()

	verifier, err := oidc.NewVerifier(oidc.Config{
		Issuer:            idp.URL,
		ClientID:          "sauti-console",
		RedirectURI:       "http://127.0.0.1/auth/callback",
		AllowInsecureHTTP: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(ServerConfig{Store: newFakeStore(), OIDC: verifier})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	noRedir := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	loginResp, err := noRedir.Get(srv.URL + "/auth/login")
	if err != nil {
		t.Fatal(err)
	}
	_ = loginResp.Body.Close()
	loc := loginResp.Header.Get("Location")
	if loginResp.StatusCode != http.StatusFound || loc == "" {
		t.Fatalf("expected 302 redirect from /auth/login, got %d %q", loginResp.StatusCode, loc)
	}
	var state string
	for _, part := range strings.Split(strings.SplitN(loc, "?", 2)[1], "&") {
		if after, ok := strings.CutPrefix(part, "state="); ok {
			state = after
		}
	}
	if state == "" {
		t.Fatal("missing state in redirect URL")
	}

	cbResp, err := http.Get(srv.URL + "/auth/callback?state=" + state + "&code=attacker-code")
	if err != nil {
		t.Fatal(err)
	}
	_ = cbResp.Body.Close()
	if cbResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 login-CSRF rejection without tx cookie, got %d", cbResp.StatusCode)
	}
}

func TestOIDCCallbackRejectsMixupIssAndImplicitTokens(t *testing.T) {
	var tokenCalls atomic.Int32
	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			tokenCalls.Add(1)
			http.Error(w, "token endpoint should not be reached", http.StatusInternalServerError)
			return
		}
		_ = json.NewEncoder(w).Encode(oidc.Discovery{
			Issuer:                idp.URL,
			AuthorizationEndpoint: idp.URL + "/auth",
			TokenEndpoint:         idp.URL + "/token",
			JWKSURI:               idp.URL + "/jwks",
			AuthorizationResponseIssParameterSupported: true,
		})
	}))
	defer idp.Close()

	idpHost, err := url.Parse(idp.URL)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := oidc.NewVerifier(oidc.Config{
		Issuer:            idp.URL,
		ClientID:          "sauti-console",
		RedirectURI:       "http://127.0.0.1/auth/callback",
		AllowInsecureHTTP: true,
		RequireAuthzIss:   true,
		HTTPClient:        egress.NewClient([]string{idpHost.Hostname()}, 5*time.Second),
	})
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(ServerConfig{Store: newFakeStore(), OIDC: verifier})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	srvHost, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	noRedir := egress.NewClient([]string{srvHost.Hostname()}, 5*time.Second)
	noRedir.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cbClient := egress.NewClient([]string{srvHost.Hostname()}, 5*time.Second)

	login := func() (state string, tx *http.Cookie) {
		t.Helper()
		loginResp, err := noRedir.Get(srv.URL + "/auth/login")
		if err != nil {
			t.Fatal(err)
		}
		_ = loginResp.Body.Close()
		loc := loginResp.Header.Get("Location")
		for _, part := range strings.Split(strings.SplitN(loc, "?", 2)[1], "&") {
			if after, ok := strings.CutPrefix(part, "state="); ok {
				state = after
			}
		}
		if state == "" {
			t.Fatal("missing state in redirect URL")
		}
		for _, c := range loginResp.Cookies() {
			if strings.HasSuffix(c.Name, "sauti_oidc_tx") {
				tx = c
			}
		}
		if tx == nil {
			t.Fatal("missing login transaction cookie")
		}
		return state, tx
	}

	callback := func(rawURL string, tx *http.Cookie) (int, string) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(tx)
		resp, err := cbClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, string(body)
	}

	state, tx := login()
	status, body := callback(srv.URL+"/auth/callback?state="+state+"&code=abc&iss=https://evil.example", tx)
	if status != http.StatusUnauthorized || !strings.Contains(body, "authentication failed") {
		t.Fatalf("mix-up iss rejection = %d %q", status, body)
	}
	if tokenCalls.Load() != 0 {
		t.Fatalf("mix-up reached token endpoint %d times", tokenCalls.Load())
	}

	state, tx = login()
	status, body = callback(srv.URL+"/auth/callback?state="+state+"&code=abc&access_token=stolen&iss="+url.QueryEscape(idp.URL), tx)
	if status != http.StatusUnauthorized || !strings.Contains(body, "implicit or hybrid responses are refused") {
		t.Fatalf("implicit token rejection = %d %q", status, body)
	}
	if tokenCalls.Load() != 0 {
		t.Fatalf("implicit callback reached token endpoint %d times", tokenCalls.Load())
	}
}

type expiringLookupStore struct {
	*fakeStore
	mu    sync.Mutex
	calls int
	expAt time.Time
}

func (e *expiringLookupStore) ConsoleLookupSession(ctx context.Context, _ []byte, _ bool, _ time.Duration) (opstore.ConsoleSession, bool, error) {
	e.mu.Lock()
	e.calls++
	n := e.calls
	exp := e.expAt
	e.mu.Unlock()
	if n == 1 {
		return opstore.ConsoleSession{
			StaffID:       uuid.NewV7(),
			Role:          string(oidc.RoleCoordinator),
			ExpiresAt:     exp,
			IdleExpiresAt: exp,
		}, true, nil
	}
	<-ctx.Done()
	return opstore.ConsoleSession{}, false, ctx.Err()
}

type deadlineWriter struct {
	httptest.ResponseRecorder
	mu        sync.Mutex
	deadlines []time.Time
}

func (d *deadlineWriter) SetWriteDeadline(t time.Time) error {
	d.mu.Lock()
	d.deadlines = append(d.deadlines, t)
	d.mu.Unlock()
	return nil
}

func TestWatchBoardExpiryReturnsUnauthenticated(t *testing.T) {
	st := &expiringLookupStore{
		fakeStore: newFakeStore(),
		expAt:     time.Now().UTC().Add(150 * time.Millisecond),
	}
	h, err := NewHandler(ServerConfig{
		Store:                st,
		StreamPollInterval:   10 * time.Millisecond,
		StreamKeepAlive:      time.Second,
		SessionCheckInterval: 10 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	cookie := &http.Cookie{Name: "__Secure-sauti_session", Value: "test-tok"}
	client := sautiv1connect.NewConsoleServiceClient(connect.NewClient(
		connecthttp.NewTransport(&http.Client{Transport: cookieRT{cookie: cookie}}, srv.URL, connecthttp.WithProtoJSON()),
	))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	stream, err := client.WatchBoard(ctx, &v1.WatchBoardRequest{})
	if err != nil {
		t.Fatalf("WatchBoard open failed: %v", err)
	}
	defer func() { _ = stream.Close() }()
	if _, err := stream.Receive(); err != nil {
		t.Fatalf("expected initial snapshot before expiry, got %v", err)
	}
	_, err = stream.Receive()
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeUnauthenticated {
		t.Fatalf("expected CodeUnauthenticated on session expiry during DB cancel, got %v", err)
	}
}

func TestSendWithDeadlineSetsAndClearsWriteDeadline(t *testing.T) {
	dw := &deadlineWriter{}
	rc := http.NewResponseController(dw)
	ctx := withResponseController(context.Background(), rc)
	called := false
	err := sendWithDeadline(ctx, func(*v1.WatchBoardResponse) error {
		called = true
		return nil
	}, &v1.WatchBoardResponse{})
	if err != nil || !called {
		t.Fatalf("sendWithDeadline failed: called=%v err=%v", called, err)
	}
	if len(dw.deadlines) != 2 || dw.deadlines[0].IsZero() || !dw.deadlines[1].IsZero() {
		t.Fatalf("expected [non-zero, zero] write deadlines, got %v", dw.deadlines)
	}
}

func TestGetFinancingSummaryMarksRBFPending(t *testing.T) {
	svc := NewService(ServerConfig{
		Store:          newFakeStore(),
		ReportingStore: fakeReporting{},
		CostRates: financing.CostRates{
			Currency:                   "UGX",
			UGXPerUSD:                  3700,
			MonthlyHostingUGX:          100000,
			MonthlyUSSDCodeUGX:         100000,
			TrainingCostPerResponderUG: 50000,
		},
		HasCostRates: true,
		Environment:  "dev",
		StartGates: config.StartGates{
			ProtocolStatus: "pending",
			GatedFlagsOn:   []string{},
		},
	})
	ctx := oidc.WithPrincipal(context.Background(), oidc.Principal{
		StaffID: uuid.NewV7(),
		Role:    oidc.RoleCoordinator,
	})
	res, err := svc.GetFinancingSummary(ctx, &v1.GetFinancingSummaryRequest{
		FiscalYear:   "FY2026/27",
		MonthsActive: 3,
	})
	if err != nil {
		t.Fatalf("GetFinancingSummary failed: %v", err)
	}
	if !strings.Contains(res.GetDisclaimer(), "M3 arrival corroboration is pending") {
		t.Fatalf("expected disclaimer to flag pending M3 RBF corroboration, got %q", res.GetDisclaimer())
	}
	if !strings.Contains(res.GetDisclaimer(), "Laboratory analytics") {
		t.Fatalf("financing disclaimer missing laboratory start gates: %q", res.GetDisclaimer())
	}
}

func TestBoardHubCoalescesConcurrentSubscribers(t *testing.T) {
	st := newFakeStore()
	da, err := oidc.NewDevAuthenticator("test")
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(ServerConfig{
		Store:                st,
		DevAuth:              da,
		StreamPollInterval:   25 * time.Millisecond,
		StreamKeepAlive:      time.Second,
		SessionCheckInterval: time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	cookie := loginCookie(t, srv.URL, "coordinator")
	const nClients = 8
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	streams := make([]sautiv1connect.ConsoleServiceWatchBoardClientStream, 0, nClients)
	for range nClients {
		cl := sautiv1connect.NewConsoleServiceClient(connect.NewClient(
			connecthttp.NewTransport(&http.Client{Transport: cookieRT{cookie: cookie}}, srv.URL, connecthttp.WithProtoJSON()),
		))
		s, err := cl.WatchBoard(ctx, &v1.WatchBoardRequest{})
		if err != nil {
			t.Fatalf("WatchBoard open failed: %v", err)
		}
		if _, err := s.Receive(); err != nil {
			t.Fatalf("WatchBoard initial receive failed: %v", err)
		}
		streams = append(streams, s)
	}
	defer func() {
		for _, s := range streams {
			_ = s.Close()
		}
	}()

	st.mu.Lock()
	beforeCalls := st.snapshotCalls
	st.cursor++
	st.mu.Unlock()

	for i, s := range streams {
		if _, err := s.Receive(); err != nil {
			t.Fatalf("subscriber %d update receive failed: %v", i, err)
		}
	}
	st.mu.Lock()
	delta := st.snapshotCalls - beforeCalls
	st.mu.Unlock()
	if delta > 2 {
		t.Fatalf("BoardHub failed to coalesce %d concurrent subscribers: snapshotCalls delta=%d (want <=2)", nClients, delta)
	}
}

func TestStepUpAuthTrustedProxiesAndBackchannelLogout(t *testing.T) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x := base64.RawURLEncoding.EncodeToString(priv.X.FillBytes(make([]byte, 32)))
	y := base64.RawURLEncoding.EncodeToString(priv.Y.FillBytes(make([]byte, 32)))
	jwk := map[string]string{"kty": "EC", "crv": "P-256", "kid": "k1", "use": "sig", "alg": "ES256", "x": x, "y": y}

	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(oidc.Discovery{
				Issuer:                idp.URL,
				AuthorizationEndpoint: idp.URL + "/auth",
				TokenEndpoint:         idp.URL + "/token",
				JWKSURI:               idp.URL + "/jwks",
				EndSessionEndpoint:    idp.URL + "/logout",
			})
		case "/jwks":
			_ = json.NewEncoder(w).Encode(map[string]any{"keys": []any{jwk}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer idp.Close()

	verifier, err := oidc.NewVerifier(oidc.Config{
		Issuer:                idp.URL,
		ClientID:              "sauti-console",
		RedirectURI:           "http://127.0.0.1/auth/callback",
		PostLogoutRedirectURI: "http://127.0.0.1/",
		AllowInsecureHTTP:     true,
	})
	if err != nil {
		t.Fatal(err)
	}

	st := newFakeStore()
	h, err := NewHandler(ServerConfig{
		Store:             st,
		OIDC:              verifier,
		PhoneOpener:       fakeOpener{plain: []byte("+256772111222")},
		TrustedProxyCIDRs: []string{"127.0.0.1/32"},
		StepUpMaxAge:      5 * time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	rawTok := "stale-auth-session-token"
	sum := oidc.SessionHash(rawTok)
	now := time.Now().UTC()
	st.sessions[string(sum)] = opstore.ConsoleSession{
		StaffID:       uuid.NewV7(),
		Role:          string(oidc.RoleCoordinator),
		DisplayName:   "Ada",
		Subject:       "sub-ada",
		SID:           "sid-bcl",
		AuthTime:      now.Add(-20 * time.Minute),
		ExpiresAt:     now.Add(time.Hour),
		IdleExpiresAt: now.Add(30 * time.Minute),
	}
	cookie := &http.Cookie{Name: "__Secure-sauti_session", Value: rawTok}
	cl := sautiv1connect.NewConsoleServiceClient(connect.NewClient(
		connecthttp.NewTransport(&http.Client{Transport: cookieRT{cookie: cookie}}, srv.URL, connecthttp.WithProtoJSON()),
	))

	if _, err := cl.RevealCallerPhone(context.Background(), &v1.RevealCallerPhoneRequest{
		IncidentId: st.incID.String(), Reason: v1.RevealReason_REVEAL_REASON_CALLBACK,
	}); err == nil {
		t.Fatal("expected RFC 9470 step-up rejection for stale AuthTime")
	} else {
		var ce *connect.Error
		if !errors.As(err, &ce) || ce.Code() != connect.CodeFailedPrecondition {
			t.Fatalf("expected CodeFailedPrecondition, got %v", err)
		}
	}

	signJWT := func(hdr, claims map[string]any) string {
		hb, _ := json.Marshal(hdr)
		pb, _ := json.Marshal(claims)
		in := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(pb)
		digest := sha256.Sum256([]byte(in))
		r, s, err := ecdsa.Sign(rand.Reader, priv, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
		return in + "." + base64.RawURLEncoding.EncodeToString(sig)
	}
	logoutJWT := signJWT(
		map[string]any{"alg": "ES256", "typ": "logout+jwt", "kid": "k1"},
		map[string]any{
			"iss": idp.URL, "sub": "sub-ada", "aud": "sauti-console",
			"iat": now.Unix(), "jti": "bcl-1", "sid": "sid-bcl",
			"events": map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}},
		},
	)
	form := url.Values{"logout_token": {logoutJWT}}.Encode()
	bclResp, err := http.Post(srv.URL+"/auth/backchannel-logout", "application/x-www-form-urlencoded", strings.NewReader(form))
	if err != nil {
		t.Fatal(err)
	}
	_ = bclResp.Body.Close()
	if bclResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from /auth/backchannel-logout, got %d", bclResp.StatusCode)
	}
	replayResp, err := http.Post(srv.URL+"/auth/backchannel-logout", "application/x-www-form-urlencoded", strings.NewReader(form))
	if err != nil {
		t.Fatal(err)
	}
	_ = replayResp.Body.Close()
	if replayResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on replayed logout_token jti, got %d", replayResp.StatusCode)
	}
	sessReq, _ := http.NewRequest(http.MethodGet, srv.URL+"/auth/session", nil)
	sessReq.AddCookie(cookie)
	sessResp, err := http.DefaultClient.Do(sessReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = sessResp.Body.Close()
	if sessResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after backchannel logout, got %d", sessResp.StatusCode)
	}

	logoutReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/logout", nil)
	logoutResp, err := http.DefaultClient.Do(logoutReq)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(logoutResp.Body)
	_ = logoutResp.Body.Close()
	if logoutResp.StatusCode != http.StatusOK || !strings.Contains(string(body), idp.URL+"/logout") {
		t.Fatalf("expected RP-initiated logout end_session_url, got status=%d body=%s", logoutResp.StatusCode, string(body))
	}

	nets, err := ParseTrustedProxies([]string{"10.0.0.0/8", "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	rTrusted := httptest.NewRequest(http.MethodGet, "/", nil)
	rTrusted.RemoteAddr = "10.0.0.5:44321"
	rTrusted.Header.Set("X-Forwarded-For", "198.51.100.1, 203.0.113.9, 10.0.0.2")
	if got := clientIP(rTrusted, nets); got != "203.0.113.9" {
		t.Fatalf("trusted proxy clientIP = %q, want 203.0.113.9", got)
	}
	rUntrusted := httptest.NewRequest(http.MethodGet, "/", nil)
	rUntrusted.RemoteAddr = "203.0.113.77:12345"
	rUntrusted.Header.Set("X-Forwarded-For", "198.51.100.1")
	if got := clientIP(rUntrusted, nets); got != "203.0.113.77" {
		t.Fatalf("untrusted remote spoofed clientIP = %q, want 203.0.113.77", got)
	}
}

// touchStore records whether each session lookup counted as activity.
type touchStore struct {
	*fakeStore
	touches []bool
}

func (s *touchStore) ConsoleLookupSession(ctx context.Context, hash []byte, touch bool, idle time.Duration) (opstore.ConsoleSession, bool, error) {
	s.touches = append(s.touches, touch)
	return s.fakeStore.ConsoleLookupSession(ctx, hash, touch, idle)
}

func TestUnattendedCallsDoNotExtendTheSession(t *testing.T) {
	st := &touchStore{fakeStore: newFakeStore()}
	h, err := NewHandler(ServerConfig{Store: st})
	if err != nil {
		t.Fatal(err)
	}
	for _, unattended := range []bool{false, true} {
		req := httptest.NewRequest(http.MethodPost, sautiv1connect.ConsoleServiceGetIncidentProcedure, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "__Secure-sauti_session", Value: "test-tok"})
		if unattended {
			req.Header.Set("Sauti-Unattended", "1")
		}
		h.ServeHTTP(httptest.NewRecorder(), req)
	}
	if want := []bool{true, false}; !slices.Equal(st.touches, want) {
		t.Fatalf("touches = %v, want %v", st.touches, want)
	}
}

// The console signs out by itself after this long without contact, so it needs the real value.
func TestSessionSaysHowLongItLastsWithoutActivity(t *testing.T) {
	st := newFakeStore()
	st.sessions[string(oidc.SessionHash("test-tok"))] = opstore.ConsoleSession{Role: string(oidc.RoleCoordinator)}
	h, err := NewHandler(ServerConfig{Store: st, SessionIdleTimeout: 12 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/auth/session", nil)
	req.AddCookie(&http.Cookie{Name: "__Secure-sauti_session", Value: "test-tok"})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var got struct {
		Authenticated      bool `json:"authenticated"`
		IdleTimeoutSeconds int  `json:"idle_timeout_seconds"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if !got.Authenticated || got.IdleTimeoutSeconds != 12*60 {
		t.Fatalf("GET /auth/session = %+v, want idle_timeout_seconds 720", got)
	}
}

// lookupErrStore fails every session lookup, as when op_session is unreachable.
type lookupErrStore struct{ *fakeStore }

func (lookupErrStore) ConsoleLookupSession(context.Context, []byte, bool, time.Duration) (opstore.ConsoleSession, bool, error) {
	return opstore.ConsoleSession{}, false, errors.New("opstore: lookup console session: connection refused")
}

// A store that cannot answer refuses access, but it is not a sign-out: 401
// makes every open console drop its session.
func TestSessionStoreFailureIsNotASignOut(t *testing.T) {
	reg := metrics.NewRegistry()
	h, err := NewHandler(ServerConfig{Store: lookupErrStore{newFakeStore()}, Metrics: reg})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(obshttp.Wrap(h, obshttp.Options{Registry: reg, Service: "console-api"})) // as cmd/console-api does
	defer srv.Close()
	cookie := &http.Cookie{Name: "__Secure-sauti_session", Value: "test-tok"}

	for _, path := range []string{"/auth/session", "/api/v1/ops/snapshot"} {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		req.AddCookie(cookie)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusServiceUnavailable {
			t.Errorf("GET %s = %d, want 503", path, resp.StatusCode)
		}
		if strings.Contains(string(body), "authenticated") || strings.Contains(string(body), "refused") {
			t.Errorf("GET %s body must state neither a session nor the cause: %q", path, body)
		}
	}

	client := sautiv1connect.NewConsoleServiceClient(connect.NewClient(
		connecthttp.NewTransport(&http.Client{Transport: cookieRT{cookie: cookie}}, srv.URL, connecthttp.WithProtoJSON()),
	))
	_, err = client.GetBoardSnapshot(context.Background(), &v1.GetBoardSnapshotRequest{})
	var ce *connect.Error
	if !errors.As(err, &ce) || ce.Code() != connect.CodeUnavailable {
		t.Errorf("GetBoardSnapshot error = %v, want CodeUnavailable", err)
	}
	// The refusal comes before the RPC counters, so only the HTTP counter tells
	// a person (SautiConsoleAPIRequestsFailing).
	refused, _ := reg.Value("sauti_http_errors_total")
	rpcs, _ := reg.Value("sauti_console_rpc_errors_total")
	if refused != 3 || rpcs != 0 {
		t.Errorf("%v HTTP errors and %v RPC errors counted, want 3 and 0", refused, rpcs)
	}
}

func TestSessionReportsOIDCAvailability(t *testing.T) {
	da, err := oidc.NewDevAuthenticator("test")
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(ServerConfig{
		Store:   newFakeStore(),
		DevAuth: da,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	resp, err := http.Get(srv.URL + "/auth/session")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated session, got %d", resp.StatusCode)
	}
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["authenticated"] != false {
		t.Fatalf("authenticated = %v, want false", body["authenticated"])
	}
	if body["dev_auth"] != true {
		t.Fatalf("dev_auth = %v, want true", body["dev_auth"])
	}
	if body["oidc"] != false {
		t.Fatalf("oidc = %v, want false when OIDC is not configured", body["oidc"])
	}

	loginReq, _ := http.NewRequest(http.MethodPost, srv.URL+"/auth/dev-login", strings.NewReader(`{"role":"coordinator"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	loginResp, err := http.DefaultClient.Do(loginReq)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = loginResp.Body.Close() }()
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("dev-login status %d", loginResp.StatusCode)
	}
	var loginBody map[string]any
	if err := json.NewDecoder(loginResp.Body).Decode(&loginBody); err != nil {
		t.Fatal(err)
	}
	if loginBody["oidc"] != false {
		t.Fatalf("dev-login oidc = %v, want false", loginBody["oidc"])
	}
}

type fakeEMS struct {
	a      emshttp.Answers
	readAt time.Time
	err    error
}

func (f *fakeEMS) Answers(context.Context) (emshttp.Answers, time.Time, error) {
	return f.a, f.readAt, f.err
}

// What the console may say about 912 depends on whether the answers are current,
// old, never read, or not connected at all (ADR-0064).
func TestTheConsoleSaysHowFar912sAnswersCanBeTrusted(t *testing.T) {
	at, arrival, request := emsAt, emsAt.Add(9*time.Minute), uuid.NewV7()
	say := func(m emslink.Message) emslink.Message { m.OccurredAt = at; return m }
	src := &fakeEMS{readAt: at.Add(time.Minute), a: emshttp.Answers{KeptSince: at, FeedReadAt: at, LastContact: &at, Withheld: 2, MoreIncidents: 4, Incidents: []emslink.Thread{
		{Reference: "483-920-1756", RequestID: &request, RequestedAt: &at, PublishedAt: &arrival, Received: true, Answered: true, MoreUnits: 3, Answers: []emslink.Message{
			say(emslink.Message{Acknowledgement: &emslink.Acknowledgement{PartnerIncidentID: "TEST-7"}}),
			say(emslink.Message{Ambulance: &emslink.Ambulance{RequestID: &request, Status: "dispatched", Unit: "unit-4", ExpectedArrivalAt: &arrival}}),
			say(emslink.Message{Ambulance: &emslink.Ambulance{Status: "at_facility", Unit: "unit-5", FacilityID: "hc_test_1"}}),
		}}, {Reference: "483-920-1757", NotGiven: true}}}}
	var logged strings.Builder
	s := NewService(ServerConfig{Store: newFakeStore(), EMS: src, DeskCallsOn: true, Logger: slog.New(slog.NewTextHandler(&logged, nil))})
	defer s.Close()
	get := func(s *Service) *v1.GetEMSLinkResponse {
		t.Helper()
		out, err := s.GetEMSLink(context.Background(), &v1.GetEMSLinkRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	got := get(s)
	if !got.GetDeskCallsOn() || !got.GetConfigured() || !got.GetReachable() || !got.GetReadAt().AsTime().Equal(src.readAt) || !got.GetKeptSince().AsTime().Equal(at) ||
		!got.GetLastContactAt().AsTime().Equal(at) || !got.GetFeedReadAt().AsTime().Equal(at) || got.GetWithheld() != 2 || got.GetMoreIncidents() != 4 || len(got.GetIncidents()) != 2 {
		t.Fatalf("current: %+v", got)
	}
	x := got.GetIncidents()[0]
	if x.GetReference() != "483-920-1756" || x.GetRequestId() != request.String() || !x.GetRequestedAt().AsTime().Equal(at) || !x.GetReceived() || got.GetIncidents()[1].GetReceived() || x.GetNotGiven() || !got.GetIncidents()[1].GetNotGiven() || !x.GetPublishedAt().AsTime().Equal(arrival) || got.GetIncidents()[1].PublishedAt != nil || !x.GetAnswered() || got.GetIncidents()[1].GetAnswered() || x.GetMoreUnits() != 3 || len(x.GetAnswers()) != 3 {
		t.Fatalf("the thread: %+v", x)
	}
	if a := x.GetAnswers()[0]; a.GetStatus() != "seen" || a.GetPartnerIncidentId() != "TEST-7" || !a.GetAt().AsTime().Equal(at) {
		t.Errorf("seen: %+v", a)
	}
	if a := x.GetAnswers()[1]; a.GetStatus() != "dispatched" || a.GetUnit() != "unit-4" || a.GetRequestId() != request.String() || !a.GetExpectedArrivalAt().AsTime().Equal(arrival) {
		t.Errorf("a unit on its way: %+v", a)
	}
	if a := x.GetAnswers()[2]; a.GetFacilityId() != "hc_test_1" || a.GetRequestId() != "" || a.ExpectedArrivalAt != nil {
		t.Errorf("a unit at a facility: %+v", a)
	}
	if y := got.GetIncidents()[1]; y.GetRequestId() != "" || y.RequestedAt != nil || len(y.GetAnswers()) != 0 {
		t.Errorf("an incident without an answer: %+v", y)
	}

	src.err = errors.New("ems-link is down")
	for range 3 {
		if got = get(s); got.GetReachable() || !got.GetConfigured() || !got.GetReadAt().AsTime().Equal(src.readAt) || len(got.GetIncidents()) != 2 {
			t.Fatalf("lost: %+v, want the last answers, marked as old", got)
		}
	}
	if n := strings.Count(logged.String(), "ems-link is down"); n != 1 {
		t.Errorf("a lost link is logged %d times in three tries", n)
	}
	src.a, src.readAt = emshttp.Answers{}, time.Time{}
	if got = get(s); !got.GetConfigured() || got.GetReachable() || got.ReadAt != nil || got.KeptSince != nil {
		t.Errorf("never read: %+v", got)
	}
	src.err, src.a, src.readAt = nil, emshttp.Answers{KeptSince: at}, at
	if got = get(s); !got.GetReachable() || got.LastContactAt != nil {
		t.Errorf("912 has never been in contact: %+v", got)
	}

	off := NewService(ServerConfig{Store: newFakeStore()})
	defer off.Close()
	if got = get(off); got.GetConfigured() || got.GetReachable() || got.GetDeskCallsOn() || got.ReadAt != nil {
		t.Errorf("no connection: %+v", got)
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.GetEMSLink(gone, &v1.GetEMSLinkRequest{}); err == nil {
		t.Error("a console that went away was answered")
	}
}

// Whoever may open an incident may see what 912 said about it, and nobody else.
func TestWhoMaySee912sAnswers(t *testing.T) {
	for _, role := range []oidc.Role{oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver, "stranger", ""} {
		if got, want := Authorize(role, sautiv1connect.ConsoleServiceGetEMSLinkProcedure), Authorize(role, sautiv1connect.ConsoleServiceGetIncidentProcedure); got != want {
			t.Errorf("%q: %v, want %v as for an incident", role, got, want)
		}
	}
}

// docs/reference/api.md tells a reviewer who may do what.
func TestTheReferenceSaysWhoMayCallWhat(t *testing.T) {
	page, err := os.ReadFile("../../../docs/reference/api.md")
	if err != nil {
		t.Fatal(err)
	}
	columns := []oidc.Role{oidc.RoleCoordinator, oidc.RoleDPO, oidc.RolePI, oidc.RoleMedicalDirector, oidc.RoleReadonlyObserver}
	for procedure, roles := range roleMatrix {
		name := path.Base(procedure)
		want := ""
		for _, role := range columns {
			if slices.Contains(roles, role) {
				want += " yes |"
			} else {
				want += " no |"
			}
		}
		if row := regexp.MustCompile("(?m)^\\| `" + name + "` \\|[^|]*\\|(.*)$").FindSubmatch(page); row == nil {
			t.Errorf("docs/reference/api.md has no row for %s", name)
		} else if string(row[1]) != want {
			t.Errorf("docs/reference/api.md: %s has%s, and the server%s", name, row[1], want)
		}
	}
}
