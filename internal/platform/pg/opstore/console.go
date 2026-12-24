package opstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"sautihealth.com/sauti/internal/consent"
	"sautihealth.com/sauti/internal/crypto"
	"sautihealth.com/sauti/internal/dispatch"
	"sautihealth.com/sauti/internal/dsr"
	"sautihealth.com/sauti/internal/followup"
	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/platform/pg/opstore/opdb"
	"sautihealth.com/sauti/internal/responder"
)

const defaultConsoleLimit = 500
const maxConsoleLimit = 2000

func clampInt32(n int64, lo, hi int32) int32 {
	if n < int64(lo) {
		return lo
	}
	if n > int64(hi) {
		return hi
	}
	if n > math.MaxInt32 {
		return math.MaxInt32
	}
	if n < math.MinInt32 {
		return math.MinInt32
	}
	return int32(n)
}

func clampConsoleLimit(n int) int32 {
	if n <= 0 {
		return defaultConsoleLimit
	}
	return clampInt32(int64(n), 1, maxConsoleLimit)
}

// ConsoleBoardCursor identifies the current operational board version for stream polling.
type ConsoleBoardCursor struct {
	IncidentsAt    time.Time
	ControlAt      time.Time
	CallsAt        time.Time
	FollowUpsAt    time.Time
	DSRAt          time.Time
	BreachAt       time.Time
	AvailabilityAt time.Time
	RespondersAt   time.Time
	IncidentCount  int64
}

// Token returns a stable digest covering every board cursor component.
func (c ConsoleBoardCursor) Token() string {
	h := sha256.New()
	fmt.Fprintf(h, "%d|%d|%d|%d|%d|%d|%d|%d|%d",
		c.IncidentsAt.UnixNano(),
		c.ControlAt.UnixNano(),
		c.CallsAt.UnixNano(),
		c.FollowUpsAt.UnixNano(),
		c.DSRAt.UnixNano(),
		c.BreachAt.UnixNano(),
		c.AvailabilityAt.UnixNano(),
		c.RespondersAt.UnixNano(),
		c.IncidentCount,
	)
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// ConsoleIncident summarizes an incident without caller PII.
type ConsoleIncident struct {
	ID              uuid.UUID
	Reference       incident.Reference
	Channel         string
	State           incident.State
	Version         int64
	Severity        incident.Severity
	LogicVersion    string
	T1              time.Time
	T2, T3, T4      *time.Time
	T5, T6, T7      *time.Time
	Escalated       bool
	Flags           []string
	MergedInto      *uuid.UUID
	Category        string
	AgeBand         string
	Ward            string
	Landmark        string
	ZoneCol         *int
	ZoneRow         *int
	LocationQuality string
	LastScreen      int
	AbsorbedCount   int
	UpdatedAt       time.Time
}

// ConsoleAlert is a single responder alert row.
type ConsoleAlert struct {
	ID            uuid.UUID
	ResponderID   uuid.UUID
	Role          responder.Role
	Ring          int
	Wave          int
	SentAt        time.Time
	Outcome       string
	DeclineReason string
	RespondedAt   *time.Time
}

// ConsoleAssignment is one accepted responder assignment.
type ConsoleAssignment struct {
	Role        responder.Role
	ResponderID uuid.UUID
	AlertID     uuid.UUID
	AcceptedAt  time.Time
	ReleasedAt  *time.Time
}

// ConsoleForward is one facility forwarding record.
type ConsoleForward struct {
	FacilityID       string
	GazetteerVersion string
	SentAt           time.Time
	AcknowledgedAt   *time.Time
	TimedOutAt       *time.Time
}

// ConsoleEscalation is an unacknowledged coordinator escalation.
type ConsoleEscalation struct {
	IncidentID uuid.UUID
	Reference  incident.Reference
	Severity   incident.Severity
	Seq        int64
	Reasons    []string
	Roles      []string
	OldestAt   time.Time
	Calls      int
	LastCallAt *time.Time
}

// ConsoleDispatchControl holds the current kill-switch state.
type ConsoleDispatchControl struct {
	Suspended bool
	Reason    string
	StaffID   *uuid.UUID
	ChangedAt time.Time
}

// ConsoleControlEntry is one row in op.dispatch_control_log.
type ConsoleControlEntry struct {
	ID         uuid.UUID
	RecordedAt time.Time
	Action     string
	Reason     string
	StaffID    *uuid.UUID
	Failures   *int
	WindowSize *int
}

// ConsoleRevealEntry is one row in op.reveal_log (no phone number).
type ConsoleRevealEntry struct {
	ID         uuid.UUID
	IncidentID uuid.UUID
	Reference  incident.Reference
	StaffID    uuid.UUID
	Reason     string
	RevealedAt time.Time
}

// ConsoleRevealedPhone holds the ciphertext returned only after op.reveal_log commits.
type ConsoleRevealedPhone struct {
	SessionID  uuid.UUID
	Sealed     crypto.Sealed
	RevealedAt time.Time
}

// ConsoleFollowUp holds a Tool 4 follow-up row without caller PII.
type ConsoleFollowUp struct {
	IncidentID    uuid.UUID
	Reference     incident.Reference
	Severity      incident.Severity
	Category      string
	T1            time.Time
	ConsentStatus consent.Status
	WaiverReason  consent.WaiverReason
	Status        followup.Status
	AttemptCount  int
	LateContact   bool
	OutcomeCode   string
	LastAttemptAt *time.Time
	NextAttemptAt *time.Time
	UpdatedBy     uuid.UUID
	UpdatedAt     time.Time
}

// ConsoleDSR holds a Data-Subject Request row (R13: 14-day clock).
type ConsoleDSR struct {
	ID             uuid.UUID
	RequestType    dsr.RequestType
	Status         dsr.Status
	IncidentID     *uuid.UUID
	SubjectRef     string
	ResolutionCode string
	ReceivedAt     time.Time
	DueAt          time.Time
	ResolvedAt     *time.Time
	StaffID        uuid.UUID
	UpdatedAt      time.Time
}

// ErrTooManyPendingAuths reports that op.console_pending_auth hit its cap.
var ErrTooManyPendingAuths = errors.New("opstore: too many pending OIDC logins")

// ConsoleBreach holds a breach register entry (R12 & Uganda DPPA §23).
type ConsoleBreach struct {
	ID                     uuid.UUID
	SummaryCode            string
	Severity               dsr.BreachSeverity
	Status                 dsr.BreachStatus
	DetectedAt             time.Time
	DueImmediate           time.Time
	Due24h                 time.Time
	Due48h                 time.Time
	Due72h                 time.Time
	Due7d                  time.Time
	ContainedAt            *time.Time
	NotifiedAuthorityAt    *time.Time
	NotifiedSubjectsAt     *time.Time
	ClosedAt               *time.Time
	PDPOForm7Ref           string
	SubjectNoticeDirective dsr.SubjectNoticeDirective
	OwnerStaffID           uuid.UUID
	UpdatedAt              time.Time
}

// ConsoleSession holds a BFF session looked up by SHA-256 hash of the cookie token.
type ConsoleSession struct {
	StaffID       uuid.UUID
	Role          string
	DisplayName   string
	Subject       string
	SID           string
	DPoPJKT       string
	AuthTime      time.Time
	ACR           string
	AMR           []string
	ExpiresAt     time.Time
	IdleExpiresAt time.Time
}

// ConsolePendingAuth holds an in-flight OIDC PKCE/nonce/binding transaction.
type ConsolePendingAuth struct {
	Nonce       string
	Verifier    string
	BindingHash []byte
	ExpiresAt   time.Time
}

// ConsoleTaskCounts holds exact SQL counts computed inside the board snapshot.
type ConsoleTaskCounts struct {
	ActiveIncidents        int
	LocationCallbacks      int
	FollowUpsPending       int
	DSRsOpen               int
	DSRsOverdue            int
	BreachesOpen           int
	ExpiringCertifications int
}

// ConsoleBoardSnapshot bundles all board state read in one consistent snapshot.
type ConsoleBoardSnapshot struct {
	Cursor          ConsoleBoardCursor
	Control         ConsoleDispatchControl
	Surge           dispatch.Surge
	Incidents       []ConsoleIncident
	Escalations     []ConsoleEscalation
	Counts          ConsoleTaskCounts
	ActiveIncidents int
	Truncated       bool
	ServerTime      time.Time
}

// ConsoleIncidentDetail bundles one incident and its dispatch trail.
type ConsoleIncidentDetail struct {
	Incident    ConsoleIncident
	Alerts      []ConsoleAlert
	Assignments []ConsoleAssignment
	Forwards    []ConsoleForward
	Events      []incident.Event
}

// ConsoleGazetteer bundles the latest active gazetteer reference data.
type ConsoleGazetteer struct {
	Version    string
	Status     string
	Hubs       []ConsoleHub
	Wards      []ConsoleWard
	Facilities []ConsoleFacility
	Landmarks  []ConsoleLandmark
}

// ConsoleHub is one dispatch hub.
type ConsoleHub struct {
	ID      string
	HubCode string
	NameEn  string
	NameLg  string
	Phone   string
	Active  bool
}

// ConsoleWard is one ward.
type ConsoleWard struct {
	ID             string
	NameEn         string
	NameLg         string
	CentreCol      int
	CentreRow      int
	DHIS2OrgUnitID string
	DispatchHubID  string
}

// ConsoleFacility is one destination health facility.
type ConsoleFacility struct {
	ID                string
	NameEn            string
	NameLg            string
	Lat               float64
	Lon               float64
	ZoneCol           int
	ZoneRow           int
	Phone             string
	ForwardingEnabled bool
	MFLCode           string
	DHIS2OrgUnitID    string
	FacilityLevel     string
	Capabilities      []string
	OperatingHours    string
}

// ConsoleLandmark is one landmark point.
type ConsoleLandmark struct {
	ID      string
	WardID  string
	NameEn  string
	NameLg  string
	Lat     float64
	Lon     float64
	ZoneCol int
	ZoneRow int
	Menu    int
}

// ConsoleBoardCursor reads the current operational board version marker.
func (s *Store) ConsoleBoardCursor(ctx context.Context) (ConsoleBoardCursor, error) {
	r, err := s.q.ConsoleBoardCursor(ctx)
	if err != nil {
		return ConsoleBoardCursor{}, fmt.Errorf("opstore: console board cursor: %w", err)
	}
	return ConsoleBoardCursor{
		IncidentsAt:    r.IncidentsAt.Time.UTC(),
		ControlAt:      r.ControlAt.Time.UTC(),
		CallsAt:        r.CallsAt.Time.UTC(),
		FollowUpsAt:    r.FollowupsAt.Time.UTC(),
		DSRAt:          r.DsrAt.Time.UTC(),
		BreachAt:       r.BreachAt.Time.UTC(),
		AvailabilityAt: r.AvailabilityAt.Time.UTC(),
		RespondersAt:   r.RespondersAt.Time.UTC(),
		IncidentCount:  r.IncidentCount,
	}, nil
}

// ConsoleLocationCallback identifies an active incident needing location follow-up.
type ConsoleLocationCallback struct {
	IncidentID uuid.UUID
	Reference  incident.Reference
	Severity   incident.Severity
	T1         time.Time
}

// ConsoleListLocationCallbacks returns active incidents flagged for location
// callback, filtering before applying limit.
func (s *Store) ConsoleListLocationCallbacks(ctx context.Context, limit int) ([]ConsoleLocationCallback, error) {
	rows, err := s.q.ConsoleListLocationCallbacks(ctx, clampConsoleLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("opstore: console location callbacks: %w", err)
	}
	out := make([]ConsoleLocationCallback, 0, len(rows))
	for _, r := range rows {
		ref, err := incident.ParseReference(r.Reference)
		if err != nil {
			return nil, err
		}
		out = append(out, ConsoleLocationCallback{
			IncidentID: uuid.UUID(r.IncidentID.Bytes),
			Reference:  ref,
			Severity:   incident.Severity(r.Severity),
			T1:         r.T1.Time.UTC(),
		})
	}
	return out, nil
}

// ConsoleBoardSnapshot reads incidents, escalations, dispatch control, and
// cursor in a single repeatable-read snapshot.
func (s *Store) ConsoleBoardSnapshot(ctx context.Context, includeTerminal bool, limit int) (ConsoleBoardSnapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return ConsoleBoardSnapshot{}, err
	}
	defer rollback(ctx, tx)
	q := s.q.WithTx(tx)

	curRow, err := q.ConsoleBoardCursor(ctx)
	if err != nil {
		return ConsoleBoardSnapshot{}, fmt.Errorf("opstore: board cursor: %w", err)
	}
	ctrlRow, err := q.ConsoleDispatchControl(ctx)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ConsoleBoardSnapshot{}, fmt.Errorf("opstore: board control: %w", err)
	}
	lim := clampConsoleLimit(limit)
	incRows, err := q.ConsoleListIncidents(ctx, opdb.ConsoleListIncidentsParams{
		IncludeTerminal: includeTerminal,
		MaxRows:         lim,
	})
	if err != nil {
		return ConsoleBoardSnapshot{}, fmt.Errorf("opstore: board incidents: %w", err)
	}
	escRows, err := q.ConsoleListUnackedEscalations(ctx)
	if err != nil {
		return ConsoleBoardSnapshot{}, fmt.Errorf("opstore: board escalations: %w", err)
	}
	cntRow, err := q.ConsoleTaskCounts(ctx)
	if err != nil {
		return ConsoleBoardSnapshot{}, fmt.Errorf("opstore: board counts: %w", err)
	}
	surgeRow, err := q.DispatchSurge(ctx)
	if err != nil {
		return ConsoleBoardSnapshot{}, fmt.Errorf("opstore: board surge: %w", err)
	}
	now, err := q.DatabaseNow(ctx)
	if err != nil {
		return ConsoleBoardSnapshot{}, fmt.Errorf("opstore: board clock: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ConsoleBoardSnapshot{}, err
	}

	incidents := make([]ConsoleIncident, 0, len(incRows))
	for _, r := range incRows {
		ci, err := mapConsoleIncident(r)
		if err != nil {
			return ConsoleBoardSnapshot{}, err
		}
		incidents = append(incidents, ci)
	}
	escalations := make([]ConsoleEscalation, 0, len(escRows))
	for _, e := range escRows {
		ref, err := incident.ParseReference(e.Reference)
		if err != nil {
			return ConsoleBoardSnapshot{}, err
		}
		escalations = append(escalations, ConsoleEscalation{
			IncidentID: uuid.UUID(e.IncidentID.Bytes),
			Reference:  ref,
			Severity:   incident.Severity(e.Severity),
			Seq:        e.Seq,
			Reasons:    e.Reasons,
			Roles:      e.Roles,
			OldestAt:   e.OldestAt.Time.UTC(),
			Calls:      int(e.Calls),
			LastCallAt: tsOpt(e.LastCallAt),
		})
	}
	totalPool := int(cntRow.ActiveIncidents)
	if includeTerminal {
		totalPool = int(curRow.IncidentCount)
	}
	return ConsoleBoardSnapshot{
		Cursor: ConsoleBoardCursor{
			IncidentsAt:    curRow.IncidentsAt.Time.UTC(),
			ControlAt:      curRow.ControlAt.Time.UTC(),
			CallsAt:        curRow.CallsAt.Time.UTC(),
			FollowUpsAt:    curRow.FollowupsAt.Time.UTC(),
			DSRAt:          curRow.DsrAt.Time.UTC(),
			BreachAt:       curRow.BreachAt.Time.UTC(),
			AvailabilityAt: curRow.AvailabilityAt.Time.UTC(),
			RespondersAt:   curRow.RespondersAt.Time.UTC(),
			IncidentCount:  curRow.IncidentCount,
		},
		Control: ConsoleDispatchControl{
			Suspended: ctrlRow.Suspended,
			Reason:    ctrlRow.Reason,
			StaffID:   idPtr(ctrlRow.StaffID),
			ChangedAt: ctrlRow.ChangedAt.Time.UTC(),
		},
		Surge: dispatch.Surge{
			Waiting:   int(surgeRow.Waiting),
			Available: int(surgeRow.Available),
			Surge:     surgeRow.Surge,
		},
		Incidents:   incidents,
		Escalations: escalations,
		Counts: ConsoleTaskCounts{
			ActiveIncidents:        int(cntRow.ActiveIncidents),
			LocationCallbacks:      int(cntRow.LocationCallbacks),
			FollowUpsPending:       int(cntRow.FollowUpsPending),
			DSRsOpen:               int(cntRow.DsrsOpen),
			DSRsOverdue:            int(cntRow.DsrsOverdue),
			BreachesOpen:           int(cntRow.BreachesOpen),
			ExpiringCertifications: int(cntRow.ExpiringCertifications),
		},
		ActiveIncidents: int(cntRow.ActiveIncidents),
		Truncated:       totalPool > len(incidents),
		ServerTime:      now.Time.UTC(),
	}, nil
}

// ConsoleDispatchControl reads only the single dispatch-control row.
func (s *Store) ConsoleDispatchControl(ctx context.Context) (ConsoleDispatchControl, error) {
	r, err := s.q.ConsoleDispatchControl(ctx)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ConsoleDispatchControl{}, nil
		}
		return ConsoleDispatchControl{}, fmt.Errorf("opstore: console dispatch control: %w", err)
	}
	return ConsoleDispatchControl{
		Suspended: r.Suspended,
		Reason:    r.Reason,
		StaffID:   idPtr(r.StaffID),
		ChangedAt: r.ChangedAt.Time.UTC(),
	}, nil
}

func mapConsoleIncident(r opdb.ConsoleListIncidentsRow) (ConsoleIncident, error) {
	ref, err := incident.ParseReference(r.Reference)
	if err != nil {
		return ConsoleIncident{}, err
	}
	ci := ConsoleIncident{
		ID:              uuid.UUID(r.ID.Bytes),
		Reference:       ref,
		Channel:         r.Channel,
		State:           incident.State(r.State),
		Version:         r.Version,
		Severity:        incident.Severity(r.Severity),
		LogicVersion:    r.LogicVersion,
		T1:              r.T1.Time.UTC(),
		T2:              tsOpt(r.T2),
		T3:              tsOpt(r.T3),
		T4:              tsOpt(r.T4),
		T5:              tsOpt(r.T5),
		T6:              tsOpt(r.T6),
		T7:              tsOpt(r.T7),
		Escalated:       r.Escalated,
		Flags:           r.Flags,
		MergedInto:      idPtr(r.MergedInto),
		Category:        r.Category,
		AgeBand:         r.AgeBand,
		Ward:            r.Ward,
		Landmark:        r.Landmark,
		LocationQuality: r.LocationQuality,
		LastScreen:      int(r.LastScreen),
		AbsorbedCount:   int(r.AbsorbedCount),
		UpdatedAt:       r.UpdatedAt.Time.UTC(),
	}
	if r.ZoneCol != nil {
		v := int(*r.ZoneCol)
		ci.ZoneCol = &v
	}
	if r.ZoneRow != nil {
		v := int(*r.ZoneRow)
		ci.ZoneRow = &v
	}
	return ci, nil
}

// ConsoleIncidentDetail reads one incident, alerts, assignments, forwards, and
// event timeline in a repeatable-read snapshot.
func (s *Store) ConsoleIncidentDetail(ctx context.Context, incidentID uuid.UUID) (ConsoleIncidentDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return ConsoleIncidentDetail{}, err
	}
	defer rollback(ctx, tx)
	ts := &Store{pool: s.pool, q: s.q.WithTx(tx)}
	p, err := ts.Projection(ctx, incidentID)
	if err != nil {
		return ConsoleIncidentDetail{}, err
	}
	updatedAt, err := ts.q.ConsoleIncidentUpdatedAt(ctx, pgID(incidentID))
	if err != nil {
		return ConsoleIncidentDetail{}, fmt.Errorf("opstore: incident updated_at: %w", err)
	}
	events, err := ts.Events(ctx, incidentID)
	if err != nil {
		return ConsoleIncidentDetail{}, err
	}
	id := pgID(incidentID)
	alertRows, err := ts.q.ConsoleListAlertsByIncident(ctx, id)
	if err != nil {
		return ConsoleIncidentDetail{}, fmt.Errorf("opstore: incident alerts: %w", err)
	}
	assignRows, err := ts.q.ConsoleListAssignmentsByIncident(ctx, id)
	if err != nil {
		return ConsoleIncidentDetail{}, fmt.Errorf("opstore: incident assignments: %w", err)
	}
	fwdRows, err := ts.q.ConsoleListForwardsByIncident(ctx, id)
	if err != nil {
		return ConsoleIncidentDetail{}, fmt.Errorf("opstore: incident forwards: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ConsoleIncidentDetail{}, err
	}

	ci := ConsoleIncident{
		ID:              p.ID,
		Reference:       p.Reference,
		Channel:         p.Channel,
		State:           p.State,
		Version:         p.Version,
		Severity:        p.Severity,
		LogicVersion:    p.LogicVersion,
		T2:              p.T[2],
		T3:              p.T[3],
		T4:              p.T[4],
		T5:              p.T[5],
		T6:              p.T[6],
		T7:              p.T[7],
		Escalated:       p.Escalated,
		Flags:           p.Flags,
		MergedInto:      p.MergedInto,
		Category:        p.Category,
		AgeBand:         p.AgeBand,
		Ward:            p.Ward,
		Landmark:        p.Landmark,
		LocationQuality: p.LocationQuality,
		LastScreen:      p.LastScreen,
		AbsorbedCount:   len(p.Absorbed),
		UpdatedAt:       updatedAt.Time.UTC(),
	}
	if p.T[1] != nil {
		ci.T1 = *p.T[1]
	} else {
		ci.T1 = p.OwnT1
	}
	if p.Zone != nil {
		c, r := p.Zone.Col, p.Zone.Row
		ci.ZoneCol, ci.ZoneRow = &c, &r
	}

	alerts := make([]ConsoleAlert, 0, len(alertRows))
	for _, a := range alertRows {
		alerts = append(alerts, ConsoleAlert{
			ID:            uuid.UUID(a.ID.Bytes),
			ResponderID:   uuid.UUID(a.ResponderID.Bytes),
			Role:          responder.Role(a.Role),
			Ring:          int(a.Ring),
			Wave:          int(a.Wave),
			SentAt:        a.SentAt.Time.UTC(),
			Outcome:       a.Outcome,
			DeclineReason: a.DeclineReason,
			RespondedAt:   tsOpt(a.RespondedAt),
		})
	}
	assignments := make([]ConsoleAssignment, 0, len(assignRows))
	for _, a := range assignRows {
		assignments = append(assignments, ConsoleAssignment{
			Role:        responder.Role(a.Role),
			ResponderID: uuid.UUID(a.ResponderID.Bytes),
			AlertID:     uuid.UUID(a.AlertID.Bytes),
			AcceptedAt:  a.AcceptedAt.Time.UTC(),
			ReleasedAt:  tsOpt(a.ReleasedAt),
		})
	}
	forwards := make([]ConsoleForward, 0, len(fwdRows))
	for _, f := range fwdRows {
		forwards = append(forwards, ConsoleForward{
			FacilityID:       f.FacilityID,
			GazetteerVersion: f.GazetteerVersion,
			SentAt:           f.SentAt.Time.UTC(),
			AcknowledgedAt:   tsOpt(f.AcknowledgedAt),
			TimedOutAt:       tsOpt(f.TimedOutAt),
		})
	}
	return ConsoleIncidentDetail{
		Incident:    ci,
		Alerts:      alerts,
		Assignments: assignments,
		Forwards:    forwards,
		Events:      events,
	}, nil
}

// ConsoleListControlLog returns the newest dispatch control log entries.
func (s *Store) ConsoleListControlLog(ctx context.Context, limit int) ([]ConsoleControlEntry, error) {
	rows, err := s.q.ConsoleListControlLog(ctx, clampConsoleLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("opstore: console control log: %w", err)
	}
	out := make([]ConsoleControlEntry, 0, len(rows))
	for _, r := range rows {
		e := ConsoleControlEntry{
			ID:         uuid.UUID(r.ID.Bytes),
			RecordedAt: r.RecordedAt.Time.UTC(),
			Action:     r.Action,
			Reason:     r.Reason,
			StaffID:    idPtr(r.StaffID),
		}
		if r.Failures != nil {
			v := int(*r.Failures)
			e.Failures = &v
		}
		if r.WindowSize != nil {
			v := int(*r.WindowSize)
			e.WindowSize = &v
		}
		out = append(out, e)
	}
	return out, nil
}

// ConsoleListRevealLog returns audited phone reveal entries without phone numbers.
func (s *Store) ConsoleListRevealLog(ctx context.Context, limit int) ([]ConsoleRevealEntry, error) {
	rows, err := s.q.ConsoleListRevealLog(ctx, clampConsoleLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("opstore: console reveal log: %w", err)
	}
	out := make([]ConsoleRevealEntry, 0, len(rows))
	for _, r := range rows {
		ref, err := incident.ParseReference(r.Reference)
		if err != nil {
			return nil, err
		}
		out = append(out, ConsoleRevealEntry{
			ID:         uuid.UUID(r.ID.Bytes),
			IncidentID: uuid.UUID(r.IncidentID.Bytes),
			Reference:  ref,
			StaffID:    uuid.UUID(r.StaffID.Bytes),
			Reason:     r.Reason,
			RevealedAt: r.RevealedAt.Time.UTC(),
		})
	}
	return out, nil
}

// ConsoleListResponders returns the non-PII responder registry view for op_console.
func (s *Store) ConsoleListResponders(ctx context.Context) ([]responder.Responder, error) {
	rows, err := s.q.ConsoleListResponders(ctx)
	if err != nil {
		return nil, fmt.Errorf("opstore: console responders: %w", err)
	}
	out := make([]responder.Responder, 0, len(rows))
	for _, r := range rows {
		x := responder.Responder{
			ID:               uuid.UUID(r.ID.Bytes),
			Role:             responder.Role(r.Role),
			Ward:             r.Ward,
			Stage:            r.Stage,
			CertifiedAt:      tsOpt(r.CertifiedAt),
			CertifiedUntil:   tsOpt(r.CertifiedUntil),
			InsuredUntil:     tsOpt(r.InsuredUntil),
			KitOK:            r.KitOk,
			ResearchConsent:  r.ResearchConsent,
			Status:           r.Status,
			Skills:           r.Skills,
			ScopeOfPractice:  r.ScopeOfPractice,
			CadreAffiliation: r.CadreAffiliation,
		}
		if r.AvailableFrom.Valid && r.AvailableUntil.Valid {
			x.Available = &responder.Period{
				From:  r.AvailableFrom.Time.UTC(),
				Until: r.AvailableUntil.Time.UTC(),
			}
		}
		out = append(out, x)
	}
	return out, nil
}

// ConsoleGetResponderByID fetches one responder by PK with active-shift-first availability.
func (s *Store) ConsoleGetResponderByID(ctx context.Context, id uuid.UUID) (responder.Responder, error) {
	r, err := s.q.ConsoleGetResponderByID(ctx, pgID(id))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return responder.Responder{}, incident.ErrNotFound
		}
		return responder.Responder{}, fmt.Errorf("opstore: console responder by id: %w", err)
	}
	x := responder.Responder{
		ID:               uuid.UUID(r.ID.Bytes),
		Role:             responder.Role(r.Role),
		Ward:             r.Ward,
		Stage:            r.Stage,
		CertifiedAt:      tsOpt(r.CertifiedAt),
		CertifiedUntil:   tsOpt(r.CertifiedUntil),
		InsuredUntil:     tsOpt(r.InsuredUntil),
		KitOK:            r.KitOk,
		ResearchConsent:  r.ResearchConsent,
		Status:           r.Status,
		Skills:           r.Skills,
		ScopeOfPractice:  r.ScopeOfPractice,
		CadreAffiliation: r.CadreAffiliation,
	}
	if r.AvailableFrom.Valid && r.AvailableUntil.Valid {
		x.Available = &responder.Period{
			From:  r.AvailableFrom.Time.UTC(),
			Until: r.AvailableUntil.Time.UTC(),
		}
	}
	return x, nil
}

// ConsoleSetResponderGates updates responder gates with staff audit attribution.
func (s *Store) ConsoleSetResponderGates(ctx context.Context, id uuid.UUID, g responder.Gates, staffID uuid.UUID) error {
	return mapErr(s.q.ConsoleSetResponderGates(ctx, opdb.ConsoleSetResponderGatesParams{
		ID:           pgID(id),
		CertifiedAt:  tsArg(g.CertifiedAt),
		InsuredUntil: tsArg(g.InsuredUntil),
		KitOk:        g.KitOK,
		Status:       g.Status,
		StaffID:      staffArg(staffID),
	}))
}

// ConsoleSetResponderQualifications updates responder qualifications with staff audit attribution.
func (s *Store) ConsoleSetResponderQualifications(ctx context.Context, id uuid.UUID, q responder.Qualifications, staffID uuid.UUID) error {
	skills := q.Skills
	if skills == nil {
		skills = []string{}
	}
	return mapErr(s.q.ConsoleSetResponderQualifications(ctx, opdb.ConsoleSetResponderQualificationsParams{
		ID:               pgID(id),
		CertifiedUntil:   tsArg(q.CertifiedUntil),
		Skills:           skills,
		ScopeOfPractice:  q.ScopeOfPractice,
		CadreAffiliation: q.CadreAffiliation,
		StaffID:          staffArg(staffID),
	}))
}

// ConsoleSetResponderAvailability toggles responder availability with staff audit attribution.
func (s *Store) ConsoleSetResponderAvailability(ctx context.Context, id uuid.UUID, available bool, staffID uuid.UUID) (responder.Period, error) {
	r, err := s.q.ConsoleSetResponderAvailability(ctx, opdb.ConsoleSetResponderAvailabilityParams{
		ID:        pgID(id),
		Available: available,
		StaffID:   staffArg(staffID),
	})
	if err != nil {
		return responder.Period{}, mapErr(err)
	}
	return responder.Period{From: r.PeriodFrom.Time.UTC(), Until: r.PeriodUntil.Time.UTC()}, nil
}

// ConsoleSplitIncidentChecked splits a merged member while optionally asserting
// the member's latest incident.merged sequence matches expectedMergeSeq.
func (s *Store) ConsoleSplitIncidentChecked(ctx context.Context, survivor, member uuid.UUID, expectedMergeSeq int64, staffID uuid.UUID) error {
	return mapErr(s.q.ConsoleSplitIncidentChecked(ctx, opdb.ConsoleSplitIncidentCheckedParams{
		SurvivorID:       pgID(survivor),
		MemberID:         pgID(member),
		ExpectedMergeSeq: expectedMergeSeq,
		StaffID:          staffArg(staffID),
	}))
}

// ConsoleRevealCallerPhone atomically writes op.reveal_log and op.outbox
// before returning the caller's sealed phone ciphertext.
func (s *Store) ConsoleRevealCallerPhone(ctx context.Context, incidentID uuid.UUID, reason string, staffID uuid.UUID) (ConsoleRevealedPhone, error) {
	r, err := s.q.ConsoleRevealCallerPhone(ctx, opdb.ConsoleRevealCallerPhoneParams{
		IncidentID: pgID(incidentID),
		Reason:     reason,
		StaffID:    staffArg(staffID),
	})
	if err != nil {
		return ConsoleRevealedPhone{}, mapErr(err)
	}
	return ConsoleRevealedPhone{
		SessionID: uuid.UUID(r.SessionID.Bytes),
		Sealed: crypto.Sealed{
			Ciphertext: r.PhoneCt,
			KeyID:      r.PhoneKeyID,
		},
		RevealedAt: r.RevealedAt.Time.UTC(),
	}, nil
}

// ConsoleAcknowledgeEscalation acknowledges an escalation sequence and writes an audit row.
func (s *Store) ConsoleAcknowledgeEscalation(ctx context.Context, incidentID uuid.UUID, seq int64, staffID uuid.UUID) error {
	return mapErr(s.q.ConsoleAcknowledgeEscalation(ctx, opdb.ConsoleAcknowledgeEscalationParams{
		IncidentID: pgID(incidentID),
		Seq:        seq,
		StaffID:    staffArg(staffID),
	}))
}

// ConsoleListFollowUps lists Tool 4 follow-up items without caller PII.
func (s *Store) ConsoleListFollowUps(ctx context.Context, limit int) ([]ConsoleFollowUp, error) {
	rows, err := s.q.ConsoleListFollowUps(ctx, clampConsoleLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("opstore: console follow-ups: %w", err)
	}
	out := make([]ConsoleFollowUp, 0, len(rows))
	for _, r := range rows {
		ref, err := incident.ParseReference(r.Reference)
		if err != nil {
			return nil, err
		}
		out = append(out, ConsoleFollowUp{
			IncidentID:    uuid.UUID(r.IncidentID.Bytes),
			Reference:     ref,
			Severity:      incident.Severity(r.Severity),
			Category:      r.Category,
			T1:            r.T1.Time.UTC(),
			ConsentStatus: consent.Status(r.ConsentStatus),
			WaiverReason:  consent.WaiverReason(r.WaiverReason),
			Status:        followup.Status(r.Status),
			AttemptCount:  int(r.AttemptCount),
			LateContact:   r.LateContact,
			OutcomeCode:   r.OutcomeCode,
			LastAttemptAt: tsOpt(r.LastAttemptAt),
			NextAttemptAt: tsOpt(r.NextAttemptAt),
			UpdatedBy:     uuid.UUID(r.UpdatedBy.Bytes),
			UpdatedAt:     r.UpdatedAt.Time.UTC(),
		})
	}
	return out, nil
}

func mapOpFollowUp(r opdb.OpFollowUp) ConsoleFollowUp {
	return ConsoleFollowUp{
		IncidentID:    uuid.UUID(r.IncidentID.Bytes),
		ConsentStatus: consent.Status(r.ConsentStatus),
		WaiverReason:  consent.WaiverReason(deref(r.WaiverReason)),
		Status:        followup.Status(r.Status),
		AttemptCount:  int(r.AttemptCount),
		LateContact:   r.LateContact,
		OutcomeCode:   r.OutcomeCode,
		LastAttemptAt: tsOpt(r.LastAttemptAt),
		NextAttemptAt: tsOpt(r.NextAttemptAt),
		UpdatedBy:     uuid.UUID(r.UpdatedBy.Bytes),
		UpdatedAt:     r.UpdatedAt.Time.UTC(),
	}
}

// ConsoleSetFollowUpConsent validates and records follow-up consent status.
func (s *Store) ConsoleSetFollowUpConsent(ctx context.Context, incidentID uuid.UUID, cs consent.Status, waiver consent.WaiverReason, staffID uuid.UUID) (ConsoleFollowUp, error) {
	if err := consent.ValidatePair(cs, waiver); err != nil {
		return ConsoleFollowUp{}, fmt.Errorf("%w: %w", incident.ErrIllegalTransition, err)
	}
	r, err := s.q.ConsoleUpsertFollowUpConsent(ctx, opdb.ConsoleUpsertFollowUpConsentParams{
		IncidentID:    pgID(incidentID),
		ConsentStatus: string(cs),
		WaiverReason:  strPtr(string(waiver)),
		StaffID:       staffArg(staffID),
	})
	if err != nil {
		return ConsoleFollowUp{}, mapErr(err)
	}
	return mapOpFollowUp(r), nil
}

// ConsoleRecordFollowUpAttempt records one Tool 4 contact attempt under consent-first rules.
func (s *Store) ConsoleRecordFollowUpAttempt(ctx context.Context, incidentID uuid.UUID, outcome followup.AttemptOutcome, outcomeCode string, staffID uuid.UUID) (ConsoleFollowUp, error) {
	if !outcome.Valid() {
		return ConsoleFollowUp{}, fmt.Errorf("%w: invalid follow-up outcome %q", incident.ErrIllegalTransition, outcome)
	}
	r, err := s.q.ConsoleRecordFollowUpAttempt(ctx, opdb.ConsoleRecordFollowUpAttemptParams{
		IncidentID:  pgID(incidentID),
		Outcome:     string(outcome),
		OutcomeCode: outcomeCode,
		StaffID:     staffArg(staffID),
	})
	if err != nil {
		return ConsoleFollowUp{}, mapErr(err)
	}
	return mapOpFollowUp(r), nil
}

func mapOpDSR(r opdb.OpDsrRequest) ConsoleDSR {
	return ConsoleDSR{
		ID:             uuid.UUID(r.ID.Bytes),
		RequestType:    dsr.RequestType(r.RequestType),
		Status:         dsr.Status(r.Status),
		IncidentID:     idPtr(r.IncidentID),
		SubjectRef:     r.SubjectRef,
		ResolutionCode: r.ResolutionCode,
		ReceivedAt:     r.ReceivedAt.Time.UTC(),
		DueAt:          r.DueAt.Time.UTC(),
		ResolvedAt:     tsOpt(r.ResolvedAt),
		StaffID:        uuid.UUID(r.StaffID.Bytes),
		UpdatedAt:      r.UpdatedAt.Time.UTC(),
	}
}

// ConsoleListDSRs returns DSR records ordered open-first by due_at.
func (s *Store) ConsoleListDSRs(ctx context.Context, limit int) ([]ConsoleDSR, error) {
	rows, err := s.q.ConsoleListDSRs(ctx, clampConsoleLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("opstore: console DSRs: %w", err)
	}
	out := make([]ConsoleDSR, 0, len(rows))
	for _, r := range rows {
		out = append(out, mapOpDSR(r))
	}
	return out, nil
}

// ConsoleCreateDSR creates a new DSR with the server-derived 14-day deadline (R13).
func (s *Store) ConsoleCreateDSR(ctx context.Context, reqType dsr.RequestType, incidentID *uuid.UUID, subjectRef string, staffID uuid.UUID) (ConsoleDSR, error) {
	if err := dsr.ValidateCreate(reqType, subjectRef); err != nil {
		return ConsoleDSR{}, fmt.Errorf("%w: %w", incident.ErrIllegalTransition, err)
	}
	r, err := s.q.ConsoleCreateDSR(ctx, opdb.ConsoleCreateDSRParams{
		RequestType: string(reqType),
		IncidentID:  pgIDPtr(incidentID),
		SubjectRef:  subjectRef,
		StaffID:     staffArg(staffID),
	})
	if err != nil {
		return ConsoleDSR{}, mapErr(err)
	}
	return mapOpDSR(r), nil
}

// ConsoleAdvanceDSR advances a DSR along its valid lifecycle edges.
func (s *Store) ConsoleAdvanceDSR(ctx context.Context, id uuid.UUID, status dsr.Status, resolutionCode string, staffID uuid.UUID) (ConsoleDSR, error) {
	if !status.Valid() {
		return ConsoleDSR{}, fmt.Errorf("%w: invalid DSR status %q", incident.ErrIllegalTransition, status)
	}
	r, err := s.q.ConsoleAdvanceDSR(ctx, opdb.ConsoleAdvanceDSRParams{
		ID:             pgID(id),
		Status:         string(status),
		ResolutionCode: resolutionCode,
		StaffID:        staffArg(staffID),
	})
	if err != nil {
		return ConsoleDSR{}, mapErr(err)
	}
	return mapOpDSR(r), nil
}

func mapOpBreach(r opdb.ConsoleListBreachesRow) ConsoleBreach {
	return ConsoleBreach{
		ID:                     uuid.UUID(r.ID.Bytes),
		SummaryCode:            r.SummaryCode,
		Severity:               dsr.BreachSeverity(r.Severity),
		Status:                 dsr.BreachStatus(r.Status),
		DetectedAt:             r.DetectedAt.Time.UTC(),
		DueImmediate:           r.DueImmediate.Time.UTC(),
		Due24h:                 r.Due24h.Time.UTC(),
		Due48h:                 r.Due48h.Time.UTC(),
		Due72h:                 r.Due72h.Time.UTC(),
		Due7d:                  r.Due7d.Time.UTC(),
		ContainedAt:            tsOpt(r.ContainedAt),
		NotifiedAuthorityAt:    tsOpt(r.NotifiedAuthorityAt),
		NotifiedSubjectsAt:     tsOpt(r.NotifiedSubjectsAt),
		ClosedAt:               tsOpt(r.ClosedAt),
		PDPOForm7Ref:           r.PdpoForm7Ref,
		SubjectNoticeDirective: dsr.SubjectNoticeDirective(r.SubjectNoticeDirective),
		OwnerStaffID:           uuid.UUID(r.OwnerStaffID.Bytes),
		UpdatedAt:              r.UpdatedAt.Time.UTC(),
	}
}

// ConsoleListBreaches returns breach register records ordered open-first by due_24h.
func (s *Store) ConsoleListBreaches(ctx context.Context, limit int) ([]ConsoleBreach, error) {
	rows, err := s.q.ConsoleListBreaches(ctx, clampConsoleLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("opstore: console breaches: %w", err)
	}
	out := make([]ConsoleBreach, 0, len(rows))
	for _, r := range rows {
		out = append(out, mapOpBreach(r))
	}
	return out, nil
}

// ConsoleCloseIncident stands down pending alerts and appends incident.closed
// as staff, which releases remaining assignments (F-75; ADR-0055).
func (s *Store) ConsoleCloseIncident(ctx context.Context, incidentID uuid.UUID, reason string, staffID uuid.UUID) (string, error) {
	state, err := s.q.ConsoleCloseIncident(ctx, opdb.ConsoleCloseIncidentParams{
		IncidentID: pgID(incidentID),
		Reason:     reason,
		StaffID:    staffArg(staffID),
	})
	if err != nil {
		return "", mapErr(err)
	}
	return state, nil
}

// ConsoleRecordBreach opens a breach record with server-derived 24h/48h/72h/7d timers (R12).
func (s *Store) ConsoleRecordBreach(ctx context.Context, summaryCode string, severity dsr.BreachSeverity, staffID uuid.UUID) (ConsoleBreach, error) {
	if err := dsr.ValidateBreachCreate(summaryCode, severity); err != nil {
		return ConsoleBreach{}, fmt.Errorf("%w: %w", incident.ErrIllegalTransition, err)
	}
	r, err := s.q.ConsoleRecordBreach(ctx, opdb.ConsoleRecordBreachParams{
		SummaryCode: summaryCode,
		Severity:    string(severity),
		StaffID:     staffArg(staffID),
	})
	if err != nil {
		return ConsoleBreach{}, mapErr(err)
	}
	return mapOpBreach(opdb.ConsoleListBreachesRow(r)), nil
}

// ConsoleUpdateBreachStage advances a breach register entry monotonically forward
// with optional Uganda PDPO Form 7 reference and subject-notification directive.
func (s *Store) ConsoleUpdateBreachStage(ctx context.Context, id uuid.UUID, status dsr.BreachStatus, pdpoForm7Ref string, directive dsr.SubjectNoticeDirective, staffID uuid.UUID) (ConsoleBreach, error) {
	if !status.Valid() {
		return ConsoleBreach{}, fmt.Errorf("%w: invalid breach status %q", incident.ErrIllegalTransition, status)
	}
	if err := dsr.ValidateBreachMetadata(pdpoForm7Ref, directive); err != nil {
		return ConsoleBreach{}, fmt.Errorf("%w: %w", incident.ErrIllegalTransition, err)
	}
	r, err := s.q.ConsoleUpdateBreachStage(ctx, opdb.ConsoleUpdateBreachStageParams{
		ID:                     pgID(id),
		Status:                 string(status),
		PdpoForm7Ref:           pdpoForm7Ref,
		SubjectNoticeDirective: string(directive),
		StaffID:                staffArg(staffID),
	})
	if err != nil {
		return ConsoleBreach{}, mapErr(err)
	}
	return mapOpBreach(opdb.ConsoleListBreachesRow(r)), nil
}

// ConsoleUpsertSession stores a hashed BFF session token server-side (role op_session).
func (s *Store) ConsoleUpsertSession(ctx context.Context, idHash []byte, sess ConsoleSession) error {
	var authTimeArg *time.Time
	if !sess.AuthTime.IsZero() {
		at := sess.AuthTime.UTC()
		authTimeArg = &at
	}
	idleExp := sess.IdleExpiresAt
	if idleExp.IsZero() || idleExp.After(sess.ExpiresAt) {
		idleExp = sess.ExpiresAt
	}
	amr := sess.AMR
	if amr == nil {
		amr = []string{}
	}
	return mapErr(s.q.ConsoleUpsertSession(ctx, opdb.ConsoleUpsertSessionParams{
		IDHash:        idHash,
		StaffID:       pgID(sess.StaffID),
		Role:          sess.Role,
		DisplayName:   sess.DisplayName,
		Subject:       sess.Subject,
		Sid:           sess.SID,
		DpopJkt:       sess.DPoPJKT,
		AuthTime:      tsArg(authTimeArg),
		Acr:           sess.ACR,
		Amr:           amr,
		ExpiresAt:     tsArg(&sess.ExpiresAt),
		IdleExpiresAt: tsArg(&idleExp),
	}))
}

// ConsoleLookupSession loads an active, non-idle BFF session by cookie SHA-256 hash
// (role op_session). When touch is true and idleTimeout > 0, last_seen_at and
// idle_expires_at slide forward atomically.
func (s *Store) ConsoleLookupSession(ctx context.Context, idHash []byte, touch bool, idleTimeout time.Duration) (ConsoleSession, bool, error) {
	idleSec := int32(0)
	if touch && idleTimeout > 0 {
		d := min(idleTimeout, 24*time.Hour)
		idleSec = clampInt32(int64(d/time.Second), 0, 86400)
	}
	rows, err := s.q.ConsoleLookupSession(ctx, opdb.ConsoleLookupSessionParams{
		IDHash:      idHash,
		Touch:       touch,
		IdleSeconds: idleSec,
	})
	if err != nil {
		return ConsoleSession{}, false, fmt.Errorf("opstore: lookup console session: %w", err)
	}
	if len(rows) == 0 {
		return ConsoleSession{}, false, nil
	}
	r := rows[0]
	var authTime time.Time
	if r.AuthTime.Valid {
		authTime = r.AuthTime.Time.UTC()
	}
	return ConsoleSession{
		StaffID:       uuid.UUID(r.StaffID.Bytes),
		Role:          r.Role,
		DisplayName:   r.DisplayName,
		Subject:       r.Subject,
		SID:           r.Sid,
		DPoPJKT:       r.DpopJkt,
		AuthTime:      authTime,
		ACR:           r.Acr,
		AMR:           r.Amr,
		ExpiresAt:     r.ExpiresAt.Time.UTC(),
		IdleExpiresAt: r.IdleExpiresAt.Time.UTC(),
	}, true, nil
}

// ConsoleDeleteSession revokes a BFF session immediately (role op_session).
func (s *Store) ConsoleDeleteSession(ctx context.Context, idHash []byte) error {
	return mapErr(s.q.ConsoleDeleteSession(ctx, idHash))
}

// ConsoleRevokeSessionsBySID deletes every active session matching OIDC sid (role op_session).
func (s *Store) ConsoleRevokeSessionsBySID(ctx context.Context, sid string) (int, error) {
	n, err := s.q.ConsoleRevokeSessionsBySID(ctx, sid)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(n), nil
}

// ConsoleRevokeSessionsBySubject deletes every active session for an OIDC sub (role op_session).
func (s *Store) ConsoleRevokeSessionsBySubject(ctx context.Context, subject string) (int, error) {
	n, err := s.q.ConsoleRevokeSessionsBySubject(ctx, subject)
	if err != nil {
		return 0, mapErr(err)
	}
	return int(n), nil
}

// ConsolePutPendingAuth persists an OIDC login transaction for HA replicas (role op_session).
func (s *Store) ConsolePutPendingAuth(ctx context.Context, stateHash []byte, pa ConsolePendingAuth, maxRows int32) error {
	capRows := int32(1024)
	if maxRows > 0 && maxRows <= 100000 {
		capRows = maxRows
	}
	err := s.q.ConsolePutPendingAuth(ctx, opdb.ConsolePutPendingAuthParams{
		StateHash:   stateHash,
		Nonce:       pa.Nonce,
		Verifier:    pa.Verifier,
		BindingHash: pa.BindingHash,
		ExpiresAt:   tsArg(&pa.ExpiresAt),
		MaxRows:     capRows,
	})
	if err != nil {
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "SA429" {
			return ErrTooManyPendingAuths
		}
		return mapErr(err)
	}
	return nil
}

// ConsoleConsumePendingAuth atomically pops an unexpired OIDC login transaction (role op_session).
func (s *Store) ConsoleConsumePendingAuth(ctx context.Context, stateHash []byte) (ConsolePendingAuth, bool, error) {
	rows, err := s.q.ConsoleConsumePendingAuth(ctx, stateHash)
	if err != nil {
		return ConsolePendingAuth{}, false, fmt.Errorf("opstore: consume pending auth: %w", err)
	}
	if len(rows) == 0 {
		return ConsolePendingAuth{}, false, nil
	}
	r := rows[0]
	return ConsolePendingAuth{
		Nonce:       r.Nonce,
		Verifier:    r.Verifier,
		BindingHash: r.BindingHash,
		ExpiresAt:   r.ExpiresAt.Time.UTC(),
	}, true, nil
}

// ConsoleApplyBackchannelLogout atomically records the logout token JTI and
// revokes matching console sessions by sid (or subject when sid is empty).
// Returns recorded=false when (issuer, jti) was already applied.
func (s *Store) ConsoleApplyBackchannelLogout(ctx context.Context, issuer, jti, sid, subject string, expiresAt time.Time) (bool, int, error) {
	row, err := s.q.ConsoleApplyBackchannelLogout(ctx, opdb.ConsoleApplyBackchannelLogoutParams{
		Issuer:    issuer,
		Jti:       jti,
		Sid:       sid,
		Subject:   subject,
		ExpiresAt: tsArg(&expiresAt),
	})
	if err != nil {
		return false, 0, mapErr(err)
	}
	return row.Recorded, int(row.RevokedCount), nil
}

// ConsoleGazetteerSnapshot returns the latest gazetteer version and reference layers.
func (s *Store) ConsoleGazetteerSnapshot(ctx context.Context) (ConsoleGazetteer, error) {
	ctx, cancel := context.WithTimeout(ctx, opTimeout)
	defer cancel()
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return ConsoleGazetteer{}, err
	}
	defer rollback(ctx, tx)
	q := s.q.WithTx(tx)

	vers, err := q.ConsoleLatestGazetteer(ctx)
	if err != nil {
		return ConsoleGazetteer{}, fmt.Errorf("opstore: latest gazetteer: %w", err)
	}
	if len(vers) == 0 {
		return ConsoleGazetteer{}, tx.Commit(ctx)
	}
	ver := vers[0].Version
	hubRows, err := q.ConsoleListHubs(ctx, ver)
	if err != nil {
		return ConsoleGazetteer{}, fmt.Errorf("opstore: gazetteer hubs: %w", err)
	}
	wardRows, err := q.ConsoleListWards(ctx, ver)
	if err != nil {
		return ConsoleGazetteer{}, fmt.Errorf("opstore: gazetteer wards: %w", err)
	}
	facRows, err := q.ConsoleListFacilities(ctx, ver)
	if err != nil {
		return ConsoleGazetteer{}, fmt.Errorf("opstore: gazetteer facilities: %w", err)
	}
	lmRows, err := q.ConsoleListLandmarks(ctx, ver)
	if err != nil {
		return ConsoleGazetteer{}, fmt.Errorf("opstore: gazetteer landmarks: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return ConsoleGazetteer{}, err
	}

	g := ConsoleGazetteer{
		Version:    ver,
		Status:     vers[0].Status,
		Hubs:       make([]ConsoleHub, 0, len(hubRows)),
		Wards:      make([]ConsoleWard, 0, len(wardRows)),
		Facilities: make([]ConsoleFacility, 0, len(facRows)),
		Landmarks:  make([]ConsoleLandmark, 0, len(lmRows)),
	}
	for _, h := range hubRows {
		g.Hubs = append(g.Hubs, ConsoleHub{
			ID: h.ID, HubCode: h.HubCode, NameEn: h.NameEn, NameLg: h.NameLg, Phone: h.Phone, Active: h.Active,
		})
	}
	for _, w := range wardRows {
		g.Wards = append(g.Wards, ConsoleWard{
			ID: w.ID, NameEn: w.NameEn, NameLg: w.NameLg,
			CentreCol: int(w.CentreCol), CentreRow: int(w.CentreRow),
			DHIS2OrgUnitID: w.Dhis2OrgunitID, DispatchHubID: w.DispatchHubID,
		})
	}
	for _, f := range facRows {
		g.Facilities = append(g.Facilities, ConsoleFacility{
			ID: f.ID, NameEn: f.NameEn, NameLg: f.NameLg, Lat: f.Lat, Lon: f.Lon,
			ZoneCol: int(f.ZoneCol), ZoneRow: int(f.ZoneRow), Phone: f.Phone,
			ForwardingEnabled: f.ForwardingEnabled, MFLCode: f.MflCode,
			DHIS2OrgUnitID: f.Dhis2OrgunitID, FacilityLevel: f.FacilityLevel,
			Capabilities: f.Capabilities, OperatingHours: f.OperatingHours,
		})
	}
	for _, l := range lmRows {
		g.Landmarks = append(g.Landmarks, ConsoleLandmark{
			ID: l.ID, WardID: l.WardID, NameEn: l.NameEn, NameLg: l.NameLg,
			Lat: l.Lat, Lon: l.Lon, ZoneCol: int(l.ZoneCol), ZoneRow: int(l.ZoneRow), Menu: int(l.Menu),
		})
	}
	return g, nil
}
