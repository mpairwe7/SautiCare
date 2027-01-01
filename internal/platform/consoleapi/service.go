package consoleapi

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"uuid"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/types/known/timestamppb"

	"sautihealth.com/sauti/internal/config"
	"sautihealth.com/sauti/internal/consent"
	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/dsr"
	"sautihealth.com/sauti/internal/emslink"
	"sautihealth.com/sauti/internal/financing"
	"sautihealth.com/sauti/internal/followup"
	"sautihealth.com/sauti/internal/incident"
	v1 "sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1"
	"sautihealth.com/sauti/internal/platform/consoleapi/gen/sauti/v1/sautiv1connect"
	"sautihealth.com/sauti/internal/platform/emshttp"
	"sautihealth.com/sauti/internal/platform/oidc"
	"sautihealth.com/sauti/internal/platform/pg/opstore"
	"sautihealth.com/sauti/internal/reporting"
	"sautihealth.com/sauti/internal/responder"
)

const (
	revealTTLSeconds       = 60
	certExpiryWarning      = 30 * 24 * time.Hour
	defaultStreamPoll      = time.Second
	defaultStreamKA        = 15 * time.Second
	defaultSessionCheckInt = 5 * time.Second
	defaultMaxStreams      = 64
	maxStreamsPerSession   = 8
	defaultListLimit       = 200
	defaultHistoryLimit    = 50
)

var errReportingUnavailable = errors.New("reporting store is not configured")

// Store abstracts the op_console PostgreSQL adapter methods used by Service.
type Store interface {
	ConsoleBoardCursor(ctx context.Context) (opstore.ConsoleBoardCursor, error)
	ConsoleBoardSnapshot(ctx context.Context, includeTerminal bool, limit int) (opstore.ConsoleBoardSnapshot, error)
	ConsoleDispatchControl(ctx context.Context) (opstore.ConsoleDispatchControl, error)
	ConsoleIncidentDetail(ctx context.Context, incidentID uuid.UUID) (opstore.ConsoleIncidentDetail, error)
	ConsoleListControlLog(ctx context.Context, limit int) ([]opstore.ConsoleControlEntry, error)
	ConsoleListLocationCallbacks(ctx context.Context, limit int) ([]opstore.ConsoleLocationCallback, error)
	ConsoleListRevealLog(ctx context.Context, limit int) ([]opstore.ConsoleRevealEntry, error)
	ConsoleRevealCallerPhone(ctx context.Context, incidentID uuid.UUID, number opstore.CallerNumber, reason string, staffID uuid.UUID) (opstore.ConsoleRevealedPhone, error)
	ConsoleFindIncident(ctx context.Context, ref incident.Reference) (uuid.UUID, bool, error)
	ConsoleAcknowledgeForward(ctx context.Context, incidentID uuid.UUID, facility string, staffID uuid.UUID) (bool, error)
	ConsoleAcknowledgeEscalation(ctx context.Context, incidentID uuid.UUID, seq int64, staffID uuid.UUID) error
	ConsoleCloseIncident(ctx context.Context, incidentID uuid.UUID, reason string, staffID uuid.UUID) (string, error)
	ConsoleRecordPhonedIn(ctx context.Context, incidentID, staffID uuid.UUID) error
	ConsoleListResponders(ctx context.Context) ([]responder.Responder, error)
	ConsoleGetResponderByID(ctx context.Context, id uuid.UUID) (responder.Responder, error)
	ConsoleSetResponderGates(ctx context.Context, id uuid.UUID, g responder.Gates, staffID uuid.UUID) error
	ConsoleSetResponderQualifications(ctx context.Context, id uuid.UUID, q responder.Qualifications, staffID uuid.UUID) error
	ConsoleSetResponderAvailability(ctx context.Context, id uuid.UUID, available bool, staffID uuid.UUID) (responder.Period, error)
	ConsoleSplitIncidentChecked(ctx context.Context, survivor, member uuid.UUID, expectedMergeSeq int64, staffID uuid.UUID) error
	ConsoleListFollowUps(ctx context.Context, limit int) ([]opstore.ConsoleFollowUp, error)
	ConsoleSetFollowUpConsent(ctx context.Context, incidentID uuid.UUID, cs consent.Status, waiver consent.WaiverReason, staffID uuid.UUID) (opstore.ConsoleFollowUp, error)
	ConsoleRecordFollowUpAttempt(ctx context.Context, incidentID uuid.UUID, outcome followup.AttemptOutcome, outcomeCode string, staffID uuid.UUID) (opstore.ConsoleFollowUp, error)
	ConsoleListDSRs(ctx context.Context, limit int) ([]opstore.ConsoleDSR, error)
	ConsoleCreateDSR(ctx context.Context, reqType dsr.RequestType, incidentID *uuid.UUID, subjectRef string, staffID uuid.UUID) (opstore.ConsoleDSR, error)
	ConsoleAdvanceDSR(ctx context.Context, id uuid.UUID, status dsr.Status, resolutionCode string, staffID uuid.UUID) (opstore.ConsoleDSR, error)
	ConsoleListBreaches(ctx context.Context, limit int) ([]opstore.ConsoleBreach, error)
	ConsoleRecordBreach(ctx context.Context, summaryCode string, severity dsr.BreachSeverity, staffID uuid.UUID) (opstore.ConsoleBreach, error)
	ConsoleUpdateBreachStage(ctx context.Context, id uuid.UUID, status dsr.BreachStatus, pdpoForm7Ref string, directive dsr.SubjectNoticeDirective, staffID uuid.UUID) (opstore.ConsoleBreach, error)
	ConsoleGazetteerSnapshot(ctx context.Context) (opstore.ConsoleGazetteer, error)
	DecideDispatch(ctx context.Context, suspend bool, reason string, staff uuid.UUID, seen dispatch.Control) (bool, error)
	AlertHistoryFor(ctx context.Context, responderID uuid.UUID, n int) ([]dispatch.AlertHistory, error)
}

// ReportingStore abstracts the op_readonly reporting query surface.
type ReportingStore interface {
	ReportingFacts(ctx context.Context, from, to time.Time) ([]reporting.IncidentRecord, []reporting.ControlEvent, error)
}

// PhoneOpener decrypts a sealed caller phone ciphertext (satisfied by *crypto.Envelope).
type PhoneOpener interface {
	Open(ctx context.Context, s crypto.Sealed, aad crypto.AAD) ([]byte, error)
}

// Service implements sautiv1connect.ConsoleServiceHandler.
type Service struct {
	cfg       ServerConfig
	streams   streamSlots
	hub       *boardHub
	metrics   *consoleMetrics
	emsDown   atomic.Bool // so that a lost link is logged once
	closed    chan struct{}
	closeOnce sync.Once
}

// NewService constructs a Service with safe streaming defaults and a shared BoardHub.
func NewService(cfg ServerConfig) *Service {
	if cfg.StreamPollInterval <= 0 {
		cfg.StreamPollInterval = defaultStreamPoll
	}
	if cfg.StreamKeepAlive <= 0 {
		cfg.StreamKeepAlive = defaultStreamKA
	}
	if cfg.SessionCheckInterval <= 0 {
		cfg.SessionCheckInterval = defaultSessionCheckInt
	}
	if cfg.MaxConcurrentStreams <= 0 {
		cfg.MaxConcurrentStreams = defaultMaxStreams
	}
	s := &Service{cfg: cfg, closed: make(chan struct{}), streams: streamSlots{bySession: map[string]int{}}}
	s.hub = newBoardHub(s)
	return s
}

// Close ends every open board and the work behind them. An orderly stop waits
// for each open call, and a board never ends by itself.
func (s *Service) Close() {
	s.closeOnce.Do(func() { close(s.closed) })
	s.hub.close()
}

// mapConnectErr gives the browser a code, and no text of the store. The cause of
// an unexpected error stays with it for the log (authInterceptor).
func mapConnectErr(err error) error {
	var input *reporting.InputError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &input):
		return connect.NewError(connect.CodeInvalidArgument, input.Error())
	case errors.Is(err, incident.ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err.Error())
	case errors.Is(err, incident.ErrForbidden):
		return connect.NewError(connect.CodePermissionDenied, err.Error())
	case errors.Is(err, incident.ErrIllegalTransition), errors.Is(err, incident.ErrSeverityLowered):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error())
	case errors.Is(err, incident.ErrVersionConflict):
		return connect.NewError(connect.CodeAborted, err.Error())
	case errors.Is(err, errReportingUnavailable):
		return connect.NewError(connect.CodeUnavailable, err.Error())
	default:
		return connect.NewError(connect.CodeInternal, "internal console error").WithCause(err)
	}
}

func parseUUID(raw, field string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(raw))
	if err != nil {
		return uuid.UUID{}, connect.NewError(connect.CodeInvalidArgument, fmt.Sprintf("invalid %s", field))
	}
	return id, nil
}

func requirePrincipal(ctx context.Context) (oidc.Principal, error) {
	p, ok := oidc.FromContext(ctx)
	if !ok {
		return oidc.Principal{}, connect.NewError(connect.CodeUnauthenticated, "authentication required")
	}
	return p, nil
}

func tsPB(t time.Time) *timestamppb.Timestamp {
	if t.IsZero() {
		return nil
	}
	return timestamppb.New(t.UTC())
}

func tsOptPB(t *time.Time) *timestamppb.Timestamp {
	if t == nil || t.IsZero() {
		return nil
	}
	return timestamppb.New(t.UTC())
}

func idStr(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

func toInt32(n int) int32 {
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	if n < math.MinInt32 {
		return math.MinInt32
	}
	return int32(n)
}

func (s *Service) buildRawSnapshot(ctx context.Context, includeTerminal bool) (*v1.BoardSnapshot, opstore.ConsoleBoardCursor, error) {
	snap, err := s.cfg.Store.ConsoleBoardSnapshot(ctx, includeTerminal, defaultListLimit)
	if err != nil {
		return nil, opstore.ConsoleBoardCursor{}, err
	}
	incidents := make([]*v1.IncidentSummary, 0, len(snap.Incidents))
	for _, inc := range snap.Incidents {
		incidents = append(incidents, toIncidentPB(inc))
	}
	escalations := make([]*v1.EscalationItem, 0, len(snap.Escalations))
	for _, e := range snap.Escalations {
		escalations = append(escalations, toEscalationPB(e))
	}
	out := &v1.BoardSnapshot{
		Sequence:    snap.Sequence,
		GeneratedAt: tsPB(snap.ServerTime),
		Control:     toControlPB(snap.Control),
		Surge: &v1.SurgeState{
			Waiting:   toInt32(snap.Surge.Waiting),
			Available: toInt32(snap.Surge.Available),
			Surge:     snap.Surge.Surge,
		},
		Incidents:   incidents,
		Escalations: escalations,
		TaskCounts: &v1.TaskCounts{
			UnackedEscalations:     toInt32(len(escalations)),
			LocationCallbacks:      toInt32(snap.Counts.LocationCallbacks),
			DeskUnanswered:         toInt32(snap.Counts.DeskUnanswered),
			DeskWaiting:            toInt32(snap.Counts.DeskWaiting),
			FollowUpsPending:       toInt32(snap.Counts.FollowUpsPending),
			DsrsOpen:               toInt32(snap.Counts.DSRsOpen),
			DsrsOverdue:            toInt32(snap.Counts.DSRsOverdue),
			BreachesOpen:           toInt32(snap.Counts.BreachesOpen),
			ExpiringCertifications: toInt32(snap.Counts.ExpiringCertifications),
		},
		Tool4Status:               followup.Tool4Status,
		CapabilityAwareForwarding: s.cfg.CapabilityAwareForwarding,
		TotalActiveCount:          toInt32(snap.ActiveIncidents),
		Truncated:                 snap.Truncated,
	}
	return out, snap.Cursor, nil
}

// GetBoardSnapshot returns one consistent, role-filtered board snapshot without caller PII.
func (s *Service) GetBoardSnapshot(ctx context.Context, req *v1.GetBoardSnapshotRequest) (*v1.GetBoardSnapshotResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	snap, _, err := s.buildRawSnapshot(ctx, req.GetIncludeTerminal())
	if err != nil {
		return nil, mapConnectErr(err)
	}
	return &v1.GetBoardSnapshotResponse{Snapshot: snapshotForRole(snap, p.Role)}, nil
}

// GetIncident returns one incident with events, alerts, assignments, and forwards.
func (s *Service) GetIncident(ctx context.Context, req *v1.GetIncidentRequest) (*v1.GetIncidentResponse, error) {
	id, err := parseUUID(req.GetIncidentId(), "incident_id")
	if err != nil {
		return nil, err
	}
	d, err := s.cfg.Store.ConsoleIncidentDetail(ctx, id)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	events := make([]*v1.IncidentEventView, 0, len(d.Events))
	for _, ev := range d.Events {
		events = append(events, &v1.IncidentEventView{
			Seq:          ev.Seq,
			Type:         string(ev.Type),
			RecordedAt:   tsPB(ev.RecordedAt),
			ActorKind:    ev.ActorKind,
			StaffId:      idStr(ev.StaffID),
			LogicVersion: ev.LogicVersion,
			PayloadJson:  string(ev.Payload),
		})
	}
	alerts := make([]*v1.AlertView, 0, len(d.Alerts))
	for _, a := range d.Alerts {
		alerts = append(alerts, &v1.AlertView{
			Id:            a.ID.String(),
			ResponderId:   a.ResponderID.String(),
			Role:          string(a.Role),
			Ring:          toInt32(a.Ring),
			Wave:          toInt32(a.Wave),
			SentAt:        tsPB(a.SentAt),
			Outcome:       a.Outcome,
			DeclineReason: a.DeclineReason,
			RespondedAt:   tsOptPB(a.RespondedAt),
		})
	}
	assigns := make([]*v1.AssignmentView, 0, len(d.Assignments))
	for _, a := range d.Assignments {
		assigns = append(assigns, &v1.AssignmentView{
			Role:        string(a.Role),
			ResponderId: a.ResponderID.String(),
			AlertId:     a.AlertID.String(),
			AcceptedAt:  tsPB(a.AcceptedAt),
			ReleasedAt:  tsOptPB(a.ReleasedAt),
		})
	}
	fwds := make([]*v1.ForwardView, 0, len(d.Forwards))
	for _, f := range d.Forwards {
		fwds = append(fwds, &v1.ForwardView{
			FacilityId:       f.FacilityID,
			GazetteerVersion: f.GazetteerVersion,
			SentAt:           tsPB(f.SentAt),
			AcknowledgedAt:   tsOptPB(f.AcknowledgedAt),
			TimedOutAt:       tsOptPB(f.TimedOutAt),
			Name:             f.Name,
			Phone:            f.Phone,
		})
	}
	return &v1.GetIncidentResponse{
		Detail: &v1.IncidentDetail{
			Incident:    toIncidentPB(d.Incident),
			Events:      events,
			Alerts:      alerts,
			Assignments: assigns,
			Forwards:    fwds,

			CallbackNumberGiven: d.CallbackGiven,
		},
	}, nil
}

// FindIncident finds a case by the reference that somebody reads out. The board
// holds the open ones only, and a long queue is cut short.
func (s *Service) FindIncident(ctx context.Context, req *v1.FindIncidentRequest) (*v1.FindIncidentResponse, error) {
	ref, err := incident.ParseReference(req.GetReference())
	if err != nil {
		// Not the value: a person may have typed something else here.
		return nil, connect.NewError(connect.CodeInvalidArgument, "no case has this reference: it has 10 digits and the last one checks the others, so read it again")
	}
	id, ok, err := s.cfg.Store.ConsoleFindIncident(ctx, ref)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	if !ok {
		return &v1.FindIncidentResponse{}, nil
	}
	return &v1.FindIncidentResponse{IncidentId: id.String()}, nil
}

// EMSSource gives what 912 has answered, and when that was read. With an error
// come the last known answers (emshttp.AnswersReader).
type EMSSource interface {
	Answers(ctx context.Context) (emshttp.Answers, time.Time, error)
}

// GetEMSLink passes on what 912 has answered (ADR-0064). Not reaching ems-link
// is no error of this call: the coordinator must see that the answers are old.
func (s *Service) GetEMSLink(ctx context.Context, _ *v1.GetEMSLinkRequest) (*v1.GetEMSLinkResponse, error) {
	out := &v1.GetEMSLinkResponse{DeskCallsOn: s.cfg.DeskCallsOn, Configured: s.cfg.EMS != nil}
	if s.cfg.EMS == nil {
		return out, nil
	}
	a, readAt, err := s.cfg.EMS.Answers(ctx)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if s.emsDown.Swap(err != nil) != (err != nil) && s.cfg.Logger != nil {
		if err != nil {
			s.cfg.Logger.ErrorContext(ctx, "912's answers cannot be read", "err", err)
		} else {
			s.cfg.Logger.InfoContext(ctx, "912's answers can be read again")
		}
	}
	out.Reachable = err == nil
	out.ReadAt, out.KeptSince, out.FeedReadAt = tsPB(readAt), tsPB(a.KeptSince), tsPB(a.FeedReadAt)
	out.LastContactAt, out.Withheld, out.MoreIncidents = tsOptPB(a.LastContact), toInt32(a.Withheld), toInt32(a.MoreIncidents)
	for _, x := range a.Incidents {
		in := &v1.EMSIncident{Reference: string(x.Reference), RequestId: idStr(x.RequestID), RequestedAt: tsOptPB(x.RequestedAt), PublishedAt: tsOptPB(x.PublishedAt),
			Received: x.Received, NotGiven: x.NotGiven, Answered: x.Answered, MoreUnits: toInt32(x.MoreUnits)}
		for _, m := range x.Answers {
			in.Answers = append(in.Answers, toEMSAnswerPB(m))
		}
		out.Incidents = append(out.Incidents, in)
	}
	return out, nil
}

func toEMSAnswerPB(m emslink.Message) *v1.EMSAnswer {
	out := &v1.EMSAnswer{At: tsPB(m.OccurredAt)}
	if m.Acknowledgement != nil {
		out.Status, out.PartnerIncidentId = "seen", m.Acknowledgement.PartnerIncidentID
	}
	if u := m.Ambulance; u != nil {
		out.Status, out.Unit, out.FacilityId = u.Status, u.Unit, u.FacilityID
		out.RequestId, out.ExpectedArrivalAt = idStr(u.RequestID), tsOptPB(u.ExpectedArrivalAt)
	}
	return out
}

// ListTasks aggregates actionable coordinator/DPO queues, enforcing each
// standalone list RPC's role check before reading or returning that queue.
func (s *Service) ListTasks(ctx context.Context, _ *v1.ListTasksRequest) (*v1.ListTasksResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	board, err := s.cfg.Store.ConsoleBoardSnapshot(ctx, false, 1)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	callbacks, err := s.cfg.Store.ConsoleListLocationCallbacks(ctx, defaultListLimit)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	responders, err := s.cfg.Store.ConsoleListResponders(ctx)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	resp := &v1.ListTasksResponse{}
	for _, e := range board.Escalations {
		resp.Escalations = append(resp.Escalations, toEscalationPB(e))
	}
	for _, cb := range callbacks {
		resp.LocationCallbacks = append(resp.LocationCallbacks, &v1.LocationCallbackTask{
			IncidentId: cb.IncidentID.String(),
			Reference:  string(cb.Reference),
			Severity:   string(cb.Severity),
			T1:         tsPB(cb.T1),
		})
	}
	if Authorize(p.Role, sautiv1connect.ConsoleServiceListFollowUpsProcedure) {
		fups, err := s.cfg.Store.ConsoleListFollowUps(ctx, defaultListLimit)
		if err != nil {
			return nil, mapConnectErr(err)
		}
		for _, f := range fups {
			resp.FollowUps = append(resp.FollowUps, toFollowUpPB(f))
		}
	}
	if Authorize(p.Role, sautiv1connect.ConsoleServiceListDSRsProcedure) {
		dsrs, err := s.cfg.Store.ConsoleListDSRs(ctx, defaultListLimit)
		if err != nil {
			return nil, mapConnectErr(err)
		}
		for _, d := range dsrs {
			resp.Dsrs = append(resp.Dsrs, toDSRPB(d, board.ServerTime))
		}
	}
	if Authorize(p.Role, sautiv1connect.ConsoleServiceListBreachesProcedure) {
		breaches, err := s.cfg.Store.ConsoleListBreaches(ctx, defaultListLimit)
		if err != nil {
			return nil, mapConnectErr(err)
		}
		for _, b := range breaches {
			resp.Breaches = append(resp.Breaches, toBreachPB(b))
		}
	}
	warnBefore := board.ServerTime.Add(certExpiryWarning)
	for _, r := range responders {
		if r.Status == "active" && ((r.CertifiedUntil != nil && !r.CertifiedUntil.After(warnBefore)) ||
			(r.InsuredUntil != nil && !r.InsuredUntil.After(warnBefore))) {
			resp.ExpiringResponders = append(resp.ExpiringResponders, toResponderPB(r, board.ServerTime))
		}
	}
	return resp, nil
}

// ListControlLog returns recent dispatch suspend/resume entries.
func (s *Service) ListControlLog(ctx context.Context, req *v1.ListControlLogRequest) (*v1.ListControlLogResponse, error) {
	rows, err := s.cfg.Store.ConsoleListControlLog(ctx, int(req.GetLimit()))
	if err != nil {
		return nil, mapConnectErr(err)
	}
	out := make([]*v1.ControlLogEntry, 0, len(rows))
	for _, r := range rows {
		e := &v1.ControlLogEntry{
			Id:         r.ID.String(),
			RecordedAt: tsPB(r.RecordedAt),
			Action:     r.Action,
			Reason:     r.Reason,
			StaffId:    idStr(r.StaffID),
		}
		if r.Failures != nil {
			e.Failures = toInt32(*r.Failures)
		}
		if r.WindowSize != nil {
			e.WindowSize = toInt32(*r.WindowSize)
		}
		out = append(out, e)
	}
	return &v1.ListControlLogResponse{Entries: out}, nil
}

// ListRevealLog returns audited phone reveal entries without phone numbers.
func (s *Service) ListRevealLog(ctx context.Context, req *v1.ListRevealLogRequest) (*v1.ListRevealLogResponse, error) {
	rows, err := s.cfg.Store.ConsoleListRevealLog(ctx, int(req.GetLimit()))
	if err != nil {
		return nil, mapConnectErr(err)
	}
	out := make([]*v1.RevealLogEntry, 0, len(rows))
	for _, r := range rows {
		out = append(out, &v1.RevealLogEntry{
			Id:         r.ID.String(),
			IncidentId: r.IncidentID.String(),
			Reference:  string(r.Reference),
			StaffId:    r.StaffID.String(),
			Reason:     r.Reason,
			RevealedAt: tsPB(r.RevealedAt),
			Number:     callerNumberPB(r.Number),
		})
	}
	return &v1.ListRevealLogResponse{Entries: out}, nil
}

// SuspendDispatch triggers the manual coordinator kill switch.
func (s *Service) SuspendDispatch(ctx context.Context, req *v1.SuspendDispatchRequest) (*v1.SuspendDispatchResponse, error) {
	control, err := s.decideDispatch(ctx, true, req.GetReason(), req.GetSeenChangedAt())
	if err != nil {
		return nil, err
	}
	return &v1.SuspendDispatchResponse{Control: control}, nil
}

// ResumeDispatch lifts the dispatch suspension.
func (s *Service) ResumeDispatch(ctx context.Context, req *v1.ResumeDispatchRequest) (*v1.ResumeDispatchResponse, error) {
	control, err := s.decideDispatch(ctx, false, req.GetReason(), req.GetSeenChangedAt())
	if err != nil {
		return nil, err
	}
	return &v1.ResumeDispatchResponse{Control: control}, nil
}

// controlReason is the rule of op.dispatch_control: a code, so that the register
// never holds free text about a person.
var controlReason = regexp.MustCompile(`^[a-z][a-z0-9_.-]{0,63}$`)

// decideDispatch suspends or resumes dispatch for a person who was shown the
// decision made at seen. Once another decision stands it changes nothing and
// says so, as sautictl does: an approval never clears a later suspension
// (ADR-0070).
func (s *Service) decideDispatch(ctx context.Context, suspend bool, reason string, seen *timestamppb.Timestamp) (*v1.DispatchControlState, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	if !controlReason.MatchString(reason) {
		return nil, connect.NewError(connect.CodeInvalidArgument, "the reason must be a code: lowercase letters, numbers and . _ - only, starting with a letter, up to 64 characters")
	}
	if !seen.IsValid() {
		return nil, connect.NewError(connect.CodeInvalidArgument, "this page does not say which decision you were shown: reload it, then decide again")
	}
	changed, err := s.cfg.Store.DecideDispatch(ctx, suspend, reason, p.StaffID, dispatch.Control{At: seen.AsTime()})
	if err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	stands, err := s.cfg.Store.ConsoleDispatchControl(ctx)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	if !changed {
		return nil, connect.NewError(connect.CodeAborted, overtaken(stands, suspend, p.StaffID))
	}
	return toControlPB(stands), nil
}

// overtaken tells a person whose decision came too late what stands instead.
func overtaken(stands opstore.ConsoleDispatchControl, suspend bool, staff uuid.UUID) string {
	state, by := "active", "by somebody else"
	if stands.Suspended {
		state = "suspended"
	}
	switch {
	case stands.StaffID == nil:
		by = "automatic"
	case *stands.StaffID == staff:
		by = "by you"
	}
	msg := fmt.Sprintf("another decision came first: dispatch is %s since %s EAT (%s, %s). Nothing changed, and this decision is not in the register",
		state, stands.ChangedAt.In(reporting.UgandaEAT).Format("02 Jan 2006, 15:04:05"), stands.Reason, by)
	if stands.Suspended != suspend {
		msg += ". If it still applies, decide again"
	}
	return msg
}

// SplitIncident splits a wrongly merged member incident off its survivor,
// optionally asserting the member's expected_merge_seq precondition.
func (s *Service) SplitIncident(ctx context.Context, req *v1.SplitIncidentRequest) (*v1.SplitIncidentResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	survivor, err := parseUUID(req.GetSurvivorId(), "survivor_id")
	if err != nil {
		return nil, err
	}
	member, err := parseUUID(req.GetMemberId(), "member_id")
	if err != nil {
		return nil, err
	}
	if err := s.cfg.Store.ConsoleSplitIncidentChecked(ctx, survivor, member, req.GetExpectedMergeSeq(), p.StaffID); err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	return &v1.SplitIncidentResponse{Split: true}, nil
}

// AcknowledgeEscalation records coordinator acknowledgement of an escalation sequence.
func (s *Service) AcknowledgeEscalation(ctx context.Context, req *v1.AcknowledgeEscalationRequest) (*v1.AcknowledgeEscalationResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(req.GetIncidentId(), "incident_id")
	if err != nil {
		return nil, err
	}
	if req.GetSeq() <= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "seq must be positive")
	}
	if err := s.cfg.Store.ConsoleAcknowledgeEscalation(ctx, id, req.GetSeq(), p.StaffID); err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	return &v1.AcknowledgeEscalationResponse{Acknowledged: true}, nil
}

// AcknowledgeForward records that a health centre took the case by telephone,
// so that Sauti stops ringing the next one.
func (s *Service) AcknowledgeForward(ctx context.Context, req *v1.AcknowledgeForwardRequest) (*v1.AcknowledgeForwardResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(req.GetIncidentId(), "incident_id")
	if err != nil {
		return nil, err
	}
	if req.GetFacilityId() == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, "facility_id is required")
	}
	recorded, err := s.cfg.Store.ConsoleAcknowledgeForward(ctx, id, req.GetFacilityId(), p.StaffID)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	return &v1.AcknowledgeForwardResponse{Recorded: recorded}, nil
}

// CloseIncident stands down in-flight alerts and closes an open incident.
// Reason is a closed code (coordinator_closed or completed), never clinical wording.
func (s *Service) CloseIncident(ctx context.Context, req *v1.CloseIncidentRequest) (*v1.CloseIncidentResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(req.GetIncidentId(), "incident_id")
	if err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(req.GetReason())
	if reason == "" {
		reason = "coordinator_closed"
	}
	state, err := s.cfg.Store.ConsoleCloseIncident(ctx, id, reason, p.StaffID)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	return &v1.CloseIncidentResponse{State: state}, nil
}

func revealReasonString(r v1.RevealReason) (string, error) {
	switch r {
	case v1.RevealReason_REVEAL_REASON_CALLBACK:
		return "callback", nil
	case v1.RevealReason_REVEAL_REASON_SAFETY_ESCALATION:
		return "safety_escalation", nil
	case v1.RevealReason_REVEAL_REASON_DSR_VERIFICATION:
		return "dsr_verification", nil
	case v1.RevealReason_REVEAL_REASON_LEGAL_ORDER:
		return "legal_order", nil
	default:
		return "", connect.NewError(connect.CodeInvalidArgument, "explicit reveal reason is required")
	}
}

func callerNumber(n v1.CallerNumber) (opstore.CallerNumber, error) {
	switch n {
	case v1.CallerNumber_CALLER_NUMBER_UNSPECIFIED, v1.CallerNumber_CALLER_NUMBER_RANG_FROM:
		return opstore.NumberRangFrom, nil
	case v1.CallerNumber_CALLER_NUMBER_CALLBACK:
		return opstore.NumberCallback, nil
	default:
		return "", connect.NewError(connect.CodeInvalidArgument, "unknown number")
	}
}

func callerNumberPB(n opstore.CallerNumber) v1.CallerNumber {
	if n == opstore.NumberCallback {
		return v1.CallerNumber_CALLER_NUMBER_CALLBACK
	}
	return v1.CallerNumber_CALLER_NUMBER_RANG_FROM
}

// RevealCallerPhone writes the append-only audit record in PostgreSQL before
// opening the sealed phone ciphertext and never logs the plaintext number.
func (s *Service) RevealCallerPhone(ctx context.Context, req *v1.RevealCallerPhoneRequest) (*v1.RevealCallerPhoneResponse, error) {
	if s.cfg.PhoneOpener == nil {
		return nil, connect.NewError(connect.CodeUnavailable, "phone decryption key is unavailable")
	}
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(req.GetIncidentId(), "incident_id")
	if err != nil {
		return nil, err
	}
	reason, err := revealReasonString(req.GetReason())
	if err != nil {
		return nil, err
	}
	number, err := callerNumber(req.GetNumber())
	if err != nil {
		return nil, err
	}
	rev, err := s.cfg.Store.ConsoleRevealCallerPhone(ctx, id, number, reason, p.StaffID)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	plain, err := s.cfg.PhoneOpener.Open(ctx, rev.Contact.Sealed, rev.Contact.AAD)
	if err != nil {
		if s.cfg.Logger != nil {
			s.cfg.Logger.Error("caller phone decryption failed after reveal authorization logged", "incident_id", id.String(), "staff_id", p.StaffID.String(), "err", err)
		}
		return nil, connect.NewError(connect.CodeInternal, "unable to decrypt caller phone after logging reveal attempt")
	}
	defer clear(plain)
	return &v1.RevealCallerPhoneResponse{
		IncidentId: id.String(),
		PhoneE164:  string(plain),
		RevealedAt: tsPB(rev.RevealedAt),
		TtlSeconds: revealTTLSeconds,
	}, nil
}

// ListResponders returns the non-PII responder registry with live eligibility.
func (s *Service) ListResponders(ctx context.Context, _ *v1.ListRespondersRequest) (*v1.ListRespondersResponse, error) {
	rows, err := s.cfg.Store.ConsoleListResponders(ctx)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	now := time.Now().UTC()
	out := make([]*v1.ResponderSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, toResponderPB(r, now))
	}
	return &v1.ListRespondersResponse{Responders: out}, nil
}

// GetResponderHistory returns recent alert outcomes and decline reasons.
func (s *Service) GetResponderHistory(ctx context.Context, req *v1.GetResponderHistoryRequest) (*v1.GetResponderHistoryResponse, error) {
	id, err := parseUUID(req.GetResponderId(), "responder_id")
	if err != nil {
		return nil, err
	}
	limit := int(req.GetLimit())
	if limit <= 0 {
		limit = defaultHistoryLimit
	}
	items, err := s.cfg.Store.AlertHistoryFor(ctx, id, limit)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	out := make([]*v1.ResponderAlertHistoryItem, 0, len(items))
	for _, h := range items {
		out = append(out, &v1.ResponderAlertHistoryItem{
			AlertId:       h.AlertID.String(),
			IncidentId:    h.IncidentID.String(),
			Role:          string(h.Role),
			SentAt:        tsPB(h.SentAt),
			Outcome:       h.Outcome,
			DeclineReason: h.DeclineReason,
			RespondedAt:   tsOptPB(h.RespondedAt),
		})
	}
	return &v1.GetResponderHistoryResponse{Items: out}, nil
}

func (s *Service) findResponderPB(ctx context.Context, id uuid.UUID) (*v1.ResponderSummary, error) {
	r, err := s.cfg.Store.ConsoleGetResponderByID(ctx, id)
	if err != nil {
		return nil, err
	}
	return toResponderPB(r, time.Now().UTC()), nil
}

// SetResponderGates updates certification, insurance, kit, and active status with staff audit.
func (s *Service) SetResponderGates(ctx context.Context, req *v1.SetResponderGatesRequest) (*v1.SetResponderGatesResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(req.GetResponderId(), "responder_id")
	if err != nil {
		return nil, err
	}
	g := responder.Gates{KitOK: req.GetKitOk(), Status: strings.TrimSpace(req.GetStatus())}
	if req.GetCertifiedAt() != nil {
		t := req.GetCertifiedAt().AsTime().UTC()
		g.CertifiedAt = &t
	}
	if req.GetInsuredUntil() != nil {
		t := req.GetInsuredUntil().AsTime().UTC()
		g.InsuredUntil = &t
	}
	if err := s.cfg.Store.ConsoleSetResponderGates(ctx, id, g, p.StaffID); err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	res, err := s.findResponderPB(ctx, id)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	return &v1.SetResponderGatesResponse{Responder: res}, nil
}

// SetResponderQualifications updates refresher expiry, skills, scope, and cadre with staff audit.
func (s *Service) SetResponderQualifications(ctx context.Context, req *v1.SetResponderQualificationsRequest) (*v1.SetResponderQualificationsResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(req.GetResponderId(), "responder_id")
	if err != nil {
		return nil, err
	}
	q := responder.Qualifications{
		Skills:           req.GetSkills(),
		ScopeOfPractice:  strings.TrimSpace(req.GetScopeOfPractice()),
		CadreAffiliation: strings.TrimSpace(req.GetCadreAffiliation()),
	}
	if req.GetCertifiedUntil() != nil {
		t := req.GetCertifiedUntil().AsTime().UTC()
		q.CertifiedUntil = &t
	}
	if err := q.Validate(); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
	}
	if err := s.cfg.Store.ConsoleSetResponderQualifications(ctx, id, q, p.StaffID); err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	res, err := s.findResponderPB(ctx, id)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	return &v1.SetResponderQualificationsResponse{Responder: res}, nil
}

// SetResponderAvailability toggles a responder on/off via console source with staff audit.
func (s *Service) SetResponderAvailability(ctx context.Context, req *v1.SetResponderAvailabilityRequest) (*v1.SetResponderAvailabilityResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(req.GetResponderId(), "responder_id")
	if err != nil {
		return nil, err
	}
	if _, err := s.cfg.Store.ConsoleSetResponderAvailability(ctx, id, req.GetAvailable(), p.StaffID); err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	res, err := s.findResponderPB(ctx, id)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	return &v1.SetResponderAvailabilityResponse{Responder: res}, nil
}

// ListFollowUps lists Tool 4 follow-up items with pending script indicator.
func (s *Service) ListFollowUps(ctx context.Context, req *v1.ListFollowUpsRequest) (*v1.ListFollowUpsResponse, error) {
	rows, err := s.cfg.Store.ConsoleListFollowUps(ctx, int(req.GetLimit()))
	if err != nil {
		return nil, mapConnectErr(err)
	}
	out := make([]*v1.FollowUpRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, toFollowUpPB(r))
	}
	return &v1.ListFollowUpsResponse{Records: out, Tool4Status: followup.Tool4Status}, nil
}

// SetFollowUpConsent records consent status before Tool 4 completion.
func (s *Service) SetFollowUpConsent(ctx context.Context, req *v1.SetFollowUpConsentRequest) (*v1.SetFollowUpConsentResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(req.GetIncidentId(), "incident_id")
	if err != nil {
		return nil, err
	}
	rec, err := s.cfg.Store.ConsoleSetFollowUpConsent(
		ctx, id,
		consent.Status(strings.TrimSpace(req.GetConsentStatus())),
		consent.WaiverReason(strings.TrimSpace(req.GetWaiverReason())),
		p.StaffID,
	)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	return &v1.SetFollowUpConsentResponse{Record: toFollowUpPB(rec)}, nil
}

// RecordFollowUpAttempt records a follow-up call attempt and updates late/untraceable flags.
func (s *Service) RecordFollowUpAttempt(ctx context.Context, req *v1.RecordFollowUpAttemptRequest) (*v1.RecordFollowUpAttemptResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(req.GetIncidentId(), "incident_id")
	if err != nil {
		return nil, err
	}
	rec, err := s.cfg.Store.ConsoleRecordFollowUpAttempt(
		ctx, id,
		followup.AttemptOutcome(strings.TrimSpace(req.GetOutcome())),
		strings.TrimSpace(req.GetOutcomeCode()),
		p.StaffID,
	)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	return &v1.RecordFollowUpAttemptResponse{Record: toFollowUpPB(rec)}, nil
}

// ListDSRs returns data-subject requests with server-evaluated overdue flags.
func (s *Service) ListDSRs(ctx context.Context, req *v1.ListDSRsRequest) (*v1.ListDSRsResponse, error) {
	rows, err := s.cfg.Store.ConsoleListDSRs(ctx, int(req.GetLimit()))
	if err != nil {
		return nil, mapConnectErr(err)
	}
	now := time.Now().UTC()
	out := make([]*v1.DSRRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, toDSRPB(r, now))
	}
	return &v1.ListDSRsResponse{Records: out}, nil
}

// CreateDSR opens a DSR request on the statutory 14-day clock (R13).
func (s *Service) CreateDSR(ctx context.Context, req *v1.CreateDSRRequest) (*v1.CreateDSRResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	var incID *uuid.UUID
	if raw := strings.TrimSpace(req.GetIncidentId()); raw != "" {
		id, err := parseUUID(raw, "incident_id")
		if err != nil {
			return nil, err
		}
		incID = &id
	}
	rec, err := s.cfg.Store.ConsoleCreateDSR(ctx, dsr.RequestType(strings.TrimSpace(req.GetRequestType())), incID, strings.TrimSpace(req.GetSubjectRef()), p.StaffID)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	return &v1.CreateDSRResponse{Record: toDSRPB(rec, time.Now().UTC())}, nil
}

// AdvanceDSR moves a DSR forward along permitted lifecycle edges.
func (s *Service) AdvanceDSR(ctx context.Context, req *v1.AdvanceDSRRequest) (*v1.AdvanceDSRResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(req.GetId(), "id")
	if err != nil {
		return nil, err
	}
	rec, err := s.cfg.Store.ConsoleAdvanceDSR(ctx, id, dsr.Status(strings.TrimSpace(req.GetStatus())), strings.TrimSpace(req.GetResolutionCode()), p.StaffID)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	return &v1.AdvanceDSRResponse{Record: toDSRPB(rec, time.Now().UTC())}, nil
}

// ListBreaches returns breach register entries ordered by earliest 24h timer.
func (s *Service) ListBreaches(ctx context.Context, req *v1.ListBreachesRequest) (*v1.ListBreachesResponse, error) {
	rows, err := s.cfg.Store.ConsoleListBreaches(ctx, int(req.GetLimit()))
	if err != nil {
		return nil, mapConnectErr(err)
	}
	out := make([]*v1.BreachRecord, 0, len(rows))
	for _, r := range rows {
		out = append(out, toBreachPB(r))
	}
	return &v1.ListBreachesResponse{Records: out}, nil
}

// RecordBreach opens a breach record with server-derived 24h/48h/72h/7d timers (R12).
func (s *Service) RecordBreach(ctx context.Context, req *v1.RecordBreachRequest) (*v1.RecordBreachResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	rec, err := s.cfg.Store.ConsoleRecordBreach(ctx, strings.TrimSpace(req.GetSummaryCode()), dsr.BreachSeverity(strings.TrimSpace(req.GetSeverity())), p.StaffID)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	return &v1.RecordBreachResponse{Record: toBreachPB(rec)}, nil
}

// UpdateBreachStage advances a breach register item monotonically forward.
func (s *Service) UpdateBreachStage(ctx context.Context, req *v1.UpdateBreachStageRequest) (*v1.UpdateBreachStageResponse, error) {
	p, err := requirePrincipal(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(req.GetId(), "id")
	if err != nil {
		return nil, err
	}
	rec, err := s.cfg.Store.ConsoleUpdateBreachStage(
		ctx, id,
		dsr.BreachStatus(strings.TrimSpace(req.GetStatus())),
		strings.TrimSpace(req.GetPdpoForm7Ref()),
		dsr.SubjectNoticeDirective(strings.TrimSpace(req.GetSubjectNoticeDirective())),
		p.StaffID,
	)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	s.hub.notifyChanged()
	return &v1.UpdateBreachStageResponse{Record: toBreachPB(rec)}, nil
}

// GetGazetteer returns the latest hubs, wards, landmarks, and facilities.
func (s *Service) GetGazetteer(ctx context.Context, _ *v1.GetGazetteerRequest) (*v1.GetGazetteerResponse, error) {
	g, err := s.cfg.Store.ConsoleGazetteerSnapshot(ctx)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	resp := &v1.GetGazetteerResponse{
		Version: g.Version,
		Status:  g.Status,
	}
	for _, h := range g.Hubs {
		resp.DispatchHubs = append(resp.DispatchHubs, &v1.DispatchHubView{
			Id: h.ID, HubCode: h.HubCode, NameEn: h.NameEn, NameLg: h.NameLg, Phone: h.Phone, Active: h.Active,
		})
	}
	for _, w := range g.Wards {
		resp.Wards = append(resp.Wards, &v1.WardView{
			Id: w.ID, NameEn: w.NameEn, NameLg: w.NameLg,
			CentreCol: toInt32(w.CentreCol), CentreRow: toInt32(w.CentreRow),
			Dhis2OrgunitId: w.DHIS2OrgUnitID, DispatchHubId: w.DispatchHubID,
		})
	}
	for _, l := range g.Landmarks {
		resp.Landmarks = append(resp.Landmarks, &v1.LandmarkView{
			Id: l.ID, WardId: l.WardID, NameEn: l.NameEn, NameLg: l.NameLg,
			Lat: l.Lat, Lon: l.Lon, ZoneCol: toInt32(l.ZoneCol), ZoneRow: toInt32(l.ZoneRow), Menu: toInt32(l.Menu),
		})
	}
	for _, f := range g.Facilities {
		resp.Facilities = append(resp.Facilities, &v1.FacilityView{
			Id: f.ID, NameEn: f.NameEn, NameLg: f.NameLg, Lat: f.Lat, Lon: f.Lon,
			ZoneCol: toInt32(f.ZoneCol), ZoneRow: toInt32(f.ZoneRow), Phone: f.Phone,
			ForwardingEnabled: f.ForwardingEnabled, MflCode: f.MFLCode,
			Dhis2OrgunitId: f.DHIS2OrgUnitID, FacilityLevel: f.FacilityLevel,
			Capabilities: f.Capabilities, OperatingHours: f.OperatingHours,
		})
	}
	return resp, nil
}

func defaultFY(now time.Time) reporting.FY {
	eat := now.In(reporting.UgandaEAT)
	start := eat.Year()
	if eat.Month() < time.July {
		start--
	}
	return reporting.FY{StartYear: start}
}

func (s *Service) buildMoHReport(ctx context.Context, fyStr, qStr string, minCell int) (reporting.Report, error) {
	if s.cfg.ReportingStore == nil {
		return reporting.Report{}, errReportingUnavailable
	}
	var fy reporting.FY
	var err error
	if strings.TrimSpace(fyStr) == "" {
		fy = defaultFY(time.Now().UTC())
	} else {
		fy, err = reporting.ParseFY(strings.TrimSpace(fyStr))
		if err != nil {
			return reporting.Report{}, err
		}
	}
	q, err := reporting.ParseQuarter(strings.TrimSpace(qStr))
	if err != nil {
		return reporting.Report{}, err
	}
	from, to, err := fy.Window(0)
	if err != nil {
		return reporting.Report{}, err
	}
	recs, ctls, err := s.cfg.ReportingStore.ReportingFacts(ctx, from, to)
	if err != nil {
		return reporting.Report{}, err
	}
	return reporting.Build(recs, ctls, s.cfg.Gazetteer, reporting.Options{
		FY:               fy,
		Quarter:          q,
		MinCellSize:      minCell,
		OutcomesRecorded: false,
	})
}

// GetMoHReport builds the observed-only MoH Strategic Plan II report and DHIS2 CSV.
func (s *Service) GetMoHReport(ctx context.Context, req *v1.GetMoHReportRequest) (*v1.GetMoHReportResponse, error) {
	rep, err := s.buildMoHReport(ctx, req.GetFiscalYear(), req.GetQuarter(), int(req.GetMinCellSize()))
	if err != nil {
		return nil, mapConnectErr(err)
	}
	var csvBuf bytes.Buffer
	if err := rep.WriteDHIS2CSV(&csvBuf); err != nil {
		return nil, mapConnectErr(err)
	}
	return &v1.GetMoHReportResponse{
		FiscalYear:             rep.FiscalYear,
		Quarter:                toInt32(rep.Quarter),
		Dhis2Period:            rep.DHIS2Period,
		WindowStartUtc:         tsPB(rep.WindowStartUTC),
		WindowEndUtc:           tsPB(rep.WindowEndUTC),
		AnnualReportDeadline:   rep.AnnualReportDeadline,
		MinCellSize:            toInt32(rep.MinCellSize),
		ObservedOnly:           rep.ObservedOnly,
		Disclaimer:             config.StampDisclaimer(rep.Disclaimer, s.cfg.Environment, s.cfg.StartGates),
		CaseloadTotal:          toInt32(rep.Caseload.Total),
		CaseloadBySeverity:     mapInt32(rep.Caseload.BySeverity),
		CaseloadByCategory:     mapInt32(rep.Caseload.ByCategory),
		CaseloadByAgeBand:      mapInt32(rep.Caseload.ByAgeBand),
		CallToDispatch:         toIntervalPB(rep.Intervals.CallToDispatch),
		DispatchToAlert:        toIntervalPB(rep.Intervals.DispatchToAlert),
		DispatchToAccept:       toIntervalPB(rep.Intervals.DispatchToAcpt),
		DispatchToScene:        toIntervalPB(rep.Intervals.DispatchToScene),
		SceneCare:              toIntervalPB(rep.Intervals.SceneCare),
		SceneToFacility:        toIntervalPB(rep.Intervals.SceneToFacility),
		CallToFacility:         toIntervalPB(rep.Intervals.CallToFacility),
		AmbulanceArrivalPct:    rep.EMS.AmbulanceArrivalPct,
		MohSp2BaselinePct:      rep.EMS.MoHBaselinePct,
		MohSp2Target_2030Pct:   rep.EMS.MoHTarget2030Pct,
		KnownTransportTotal:    toInt32(rep.EMS.KnownTransportTotal),
		ArrivedOnSceneCount:    toInt32(rep.EMS.ArrivedOnSceneCount),
		ReachedFacilityCount:   toInt32(rep.EMS.ReachedFacilityCount),
		EscalatedIncidentCount: toInt32(rep.EMS.EscalatedIncidentCount),
		OutcomesAvailable:      rep.MPDSR.OutcomesAvailable,
		ObstetricIncidents:     toInt32(rep.MPDSR.ObstetricIncidents),
		NewbornIncidents:       toInt32(rep.MPDSR.NewbornIncidents),
		Under_5Incidents:       toInt32(rep.MPDSR.Under5Incidents),
		MaternalDeaths:         toCellPB(rep.MPDSR.MaternalDeaths),
		Stillbirths:            toCellPB(rep.MPDSR.Stillbirths),
		NeonatalDeaths:         toCellPB(rep.MPDSR.NeonatalDeaths),
		MergedDuplicateCalls:   toInt32(rep.HNAP.MergedDuplicateCalls),
		MultiCallerIncidents:   toInt32(rep.HNAP.MultiCallerIncidents),
		OutbreakFlagged:        toInt32(rep.HNAP.OutbreakFlagged),
		DispatchSuspensions:    toInt32(rep.HNAP.DispatchSuspensions),
		StoppingRuleBreaches:   toInt32(rep.HNAP.StoppingRuleBreaches),
		Dhis2Csv:               csvBuf.String(),
	}, nil
}

// GetFinancingSummary builds observed UGX unit-cost accounting and RBF claim summaries.
func (s *Service) GetFinancingSummary(ctx context.Context, req *v1.GetFinancingSummaryRequest) (*v1.GetFinancingSummaryResponse, error) {
	if s.cfg.ReportingStore == nil {
		return nil, mapConnectErr(errReportingUnavailable)
	}
	if !s.cfg.HasCostRates {
		return nil, connect.NewError(connect.CodeUnavailable, "cost rates are not configured")
	}
	fy := defaultFY(time.Now().UTC())
	var err error
	if raw := strings.TrimSpace(req.GetFiscalYear()); raw != "" {
		fy, err = reporting.ParseFY(raw)
		if err != nil {
			return nil, mapConnectErr(err)
		}
	}
	q, err := reporting.ParseQuarter(strings.TrimSpace(req.GetQuarter()))
	if err != nil {
		return nil, mapConnectErr(err)
	}
	from, to, err := fy.Window(q)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	recs, _, err := s.cfg.ReportingStore.ReportingFacts(ctx, from, to)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	inputs := make([]financing.IncidentCostInput, 0, len(recs))
	for _, r := range recs {
		if r.State == incident.StateMerged {
			continue
		}
		inputs = append(inputs, financing.IncidentCostInput{
			Category:            r.Category,
			AgeBand:             r.AgeBand,
			Severity:            r.Severity,
			DestinationFacility: r.DestinationFacility,
			FacilityOrgUnit:     r.FacilityOrgUnit,
			FacilityMFLCode:     r.FacilityMFLCode,
			TransportMode:       r.TransportMode,
			ArrivalGrade:        r.ArrivalGrade,
			RespondersByRole:    r.RespondersByRole,
			T1:                  r.T1,
			T5:                  r.T5,
			T7:                  r.T7,
		})
	}
	months := int(req.GetMonthsActive())
	if months < 0 {
		months = 0
	}
	trained := int(req.GetTrainedResponders())
	if trained < 0 {
		trained = 0
	}
	ev, err := financing.EvaluateUnitCosts(inputs, s.cfg.CostRates, months, trained)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	rbf, err := financing.BuildRBFClaimPack(inputs, s.cfg.Gazetteer, fy, q)
	if err != nil {
		return nil, mapConnectErr(err)
	}
	slicesPB := make([]*v1.FundingSliceView, 0, len(ev.ByFundingSource))
	for src, sl := range ev.ByFundingSource {
		slicesPB = append(slicesPB, &v1.FundingSliceView{
			FundingSource:   string(src),
			Incidents:       toInt32(sl.Incidents),
			VariableCostUgx: sl.VariableCostUGX,
		})
	}
	slices.SortFunc(slicesPB, func(a, b *v1.FundingSliceView) int {
		return cmp.Compare(a.FundingSource, b.FundingSource)
	})
	claims := make([]*v1.RBFClaimLineView, 0, len(rbf.Claims))
	for _, cl := range rbf.Claims {
		claims = append(claims, &v1.RBFClaimLineView{
			FacilityId:      cl.FacilityID,
			FacilityMflCode: cl.FacilityMFLCode,
			FacilityOrgUnit: cl.FacilityOrgUnit,
			Indicator:       cl.Indicator,
			VerifiedCount:   toInt32(cl.VerifiedCount),
		})
	}
	return &v1.GetFinancingSummaryResponse{
		Currency:                         ev.Currency,
		ObservedOnly:                     ev.ObservedOnly,
		CallerFeeUgx:                     ev.CallerFeeUGX,
		Disclaimer:                       config.StampDisclaimer(ev.Disclaimer+" M3 arrival corroboration is pending; RBF verified claim counts are unavailable until arrival-grade and audit-reference evidence are wired.", s.cfg.Environment, s.cfg.StartGates),
		IncidentCount:                    toInt32(ev.IncidentCount),
		CorroboratedArrivals:             toInt32(ev.CorroboratedArrivals),
		RmncahIncidents:                  toInt32(ev.RMNCAHIncidents),
		AmbulanceDispatchesSaved:         toInt32(ev.AmbulanceDispatchesSaved),
		VariableCostUgx:                  ev.VariableCostUGX,
		FixedHostingAndCodeUgx:           ev.FixedHostingAndCodeUGX,
		TrainingCostUgx:                  ev.TrainingCostUGX,
		TotalCostUgx:                     ev.TotalCostUGX,
		TotalCostUsd:                     ev.TotalCostUSD,
		CostPerIncidentUgx:               ev.CostPerIncidentUGX,
		CostPerCorroboratedArrivalUgx:    ev.CostPerCorroboratedArrivalUGX,
		VariableCostPerRmncahIncidentUgx: ev.VariableCostPerRMNCAHIncidentUGX,
		ByFundingSource:                  slicesPB,
		RbfVerifiedTotal:                 toInt32(rbf.VerifiedTotal),
		RbfExcludedUnverified:            toInt32(rbf.Excluded.UnverifiedArrival),
		RbfExcludedMissingAudit:          toInt32(rbf.Excluded.MissingAuditRef),
		RbfExcludedIncompleteArrival:     toInt32(rbf.Excluded.IncompleteFacilityArrival),
		RbfClaims:                        claims,
	}, nil
}

func toControlPB(c opstore.ConsoleDispatchControl) *v1.DispatchControlState {
	return &v1.DispatchControlState{Suspended: c.Suspended, Reason: c.Reason, StaffId: idStr(c.StaffID), ChangedAt: tsPB(c.ChangedAt)}
}

func toIncidentPB(in opstore.ConsoleIncident) *v1.IncidentSummary {
	out := &v1.IncidentSummary{
		Id:              in.ID.String(),
		Reference:       string(in.Reference),
		Channel:         in.Channel,
		State:           string(in.State),
		Version:         in.Version,
		Severity:        string(in.Severity),
		LogicVersion:    in.LogicVersion,
		Category:        in.Category,
		AgeBand:         in.AgeBand,
		Ward:            in.Ward,
		Landmark:        in.Landmark,
		LocationQuality: in.LocationQuality,
		LastScreen:      toInt32(in.LastScreen),
		Escalated:       in.Escalated,
		Flags:           in.Flags,
		MergedInto:      idStr(in.MergedInto),
		AbsorbedCount:   toInt32(in.AbsorbedCount),
		T1:              tsPB(in.T1),
		T2:              tsOptPB(in.T2),
		T3:              tsOptPB(in.T3),
		T4:              tsOptPB(in.T4),
		T5:              tsOptPB(in.T5),
		T6:              tsOptPB(in.T6),
		T7:              tsOptPB(in.T7),
		UpdatedAt:       tsPB(in.UpdatedAt),
	}
	if e := in.EMS; e != nil {
		out.Ems = &v1.EMSRecord{DeskCalls: toInt32(e.DeskCalls), DeskLastCallAt: tsOptPB(e.DeskLastCallAt), DeskConfirmedAt: tsOptPB(e.DeskConfirmedAt),
			DeskUnansweredAt: tsOptPB(e.DeskUnansweredAt), AmbulanceAskedAt: tsOptPB(e.AmbulanceAskedAt), DeskCallsStopped: e.DeskCallsStopped,
			PhonedInAt: tsOptPB(e.PhonedInAt)}
	}
	if in.ZoneCol != nil && in.ZoneRow != nil {
		out.HasZone = true
		out.ZoneCol = toInt32(*in.ZoneCol)
		out.ZoneRow = toInt32(*in.ZoneRow)
	}
	return out
}

func toEscalationPB(e opstore.ConsoleEscalation) *v1.EscalationItem {
	return &v1.EscalationItem{
		IncidentId: e.IncidentID.String(),
		Reference:  string(e.Reference),
		Severity:   string(e.Severity),
		Seq:        e.Seq,
		Reasons:    e.Reasons,
		Roles:      e.Roles,
		OldestAt:   tsPB(e.OldestAt),
		Calls:      toInt32(e.Calls),
		LastCallAt: tsOptPB(e.LastCallAt),
	}
}

func toResponderPB(r responder.Responder, now time.Time) *v1.ResponderSummary {
	onShift := r.AvailableAt(now)
	out := &v1.ResponderSummary{
		Id:               r.ID.String(),
		Role:             string(r.Role),
		Ward:             r.Ward,
		Stage:            r.Stage,
		CertifiedAt:      tsOptPB(r.CertifiedAt),
		CertifiedUntil:   tsOptPB(r.CertifiedUntil),
		InsuredUntil:     tsOptPB(r.InsuredUntil),
		KitOk:            r.KitOK,
		ResearchConsent:  r.ResearchConsent,
		Status:           r.Status,
		Skills:           r.Skills,
		ScopeOfPractice:  r.ScopeOfPractice,
		CadreAffiliation: r.CadreAffiliation,
		OnShiftNow:       onShift,
	}
	if r.Available != nil {
		out.AvailableFrom = tsPB(r.Available.From)
		out.AvailableUntil = tsPB(r.Available.Until)
	}
	if err := r.Gates(now); err != nil {
		out.GateFailureReason = err.Error()
	} else {
		out.EligibleNow = onShift
		if !onShift {
			out.GateFailureReason = "off shift"
		}
	}
	return out
}

func toFollowUpPB(f opstore.ConsoleFollowUp) *v1.FollowUpRecord {
	return &v1.FollowUpRecord{
		IncidentId:    f.IncidentID.String(),
		Reference:     string(f.Reference),
		Severity:      string(f.Severity),
		Category:      f.Category,
		T1:            tsPB(f.T1),
		ConsentStatus: string(f.ConsentStatus),
		WaiverReason:  string(f.WaiverReason),
		Status:        string(f.Status),
		AttemptCount:  toInt32(f.AttemptCount),
		LateContact:   f.LateContact,
		OutcomeCode:   f.OutcomeCode,
		LastAttemptAt: tsOptPB(f.LastAttemptAt),
		NextAttemptAt: tsOptPB(f.NextAttemptAt),
		UpdatedBy:     f.UpdatedBy.String(),
		UpdatedAt:     tsPB(f.UpdatedAt),
	}
}

func toDSRPB(d opstore.ConsoleDSR, now time.Time) *v1.DSRRecord {
	return &v1.DSRRecord{
		Id:             d.ID.String(),
		RequestType:    string(d.RequestType),
		Status:         string(d.Status),
		IncidentId:     idStr(d.IncidentID),
		SubjectRef:     d.SubjectRef,
		ResolutionCode: d.ResolutionCode,
		ReceivedAt:     tsPB(d.ReceivedAt),
		DueAt:          tsPB(d.DueAt),
		ResolvedAt:     tsOptPB(d.ResolvedAt),
		StaffId:        d.StaffID.String(),
		UpdatedAt:      tsPB(d.UpdatedAt),
		Overdue:        dsr.IsOverdue(d.Status, d.DueAt, now),
	}
}

func toBreachPB(b opstore.ConsoleBreach) *v1.BreachRecord {
	return &v1.BreachRecord{
		Id:                     b.ID.String(),
		SummaryCode:            b.SummaryCode,
		Severity:               string(b.Severity),
		Status:                 string(b.Status),
		DetectedAt:             tsPB(b.DetectedAt),
		DueImmediate:           tsPB(b.DueImmediate),
		Due_24H:                tsPB(b.Due24h),
		Due_48H:                tsPB(b.Due48h),
		Due_72H:                tsPB(b.Due72h),
		Due_7D:                 tsPB(b.Due7d),
		ContainedAt:            tsOptPB(b.ContainedAt),
		NotifiedAuthorityAt:    tsOptPB(b.NotifiedAuthorityAt),
		NotifiedSubjectsAt:     tsOptPB(b.NotifiedSubjectsAt),
		ClosedAt:               tsOptPB(b.ClosedAt),
		OwnerStaffId:           b.OwnerStaffID.String(),
		UpdatedAt:              tsPB(b.UpdatedAt),
		PdpoForm7Ref:           b.PDPOForm7Ref,
		SubjectNoticeDirective: string(b.SubjectNoticeDirective),
	}
}

func toCellPB(c reporting.CellValue) *v1.CellValueView {
	out := &v1.CellValueView{Display: c.Display, Suppressed: c.Suppressed}
	if c.Count != nil {
		v := toInt32(*c.Count)
		out.Count = &v
	}
	return out
}

func toIntervalPB(s reporting.IntervalStats) *v1.IntervalStatsView {
	return &v1.IntervalStatsView{
		Count:         toInt32(s.Count),
		MedianSeconds: s.MedianSeconds,
		P90Seconds:    s.P90Seconds,
	}
}

func mapInt32(m map[string]int) map[string]int32 {
	out := make(map[string]int32, len(m))
	for k, v := range m {
		out[k] = toInt32(v)
	}
	return out
}
