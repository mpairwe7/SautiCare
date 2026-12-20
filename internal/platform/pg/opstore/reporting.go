package opstore

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"sautihealth.com/sauti/internal/incident"
	"sautihealth.com/sauti/internal/platform/pg/opstore/opdb"
	"sautihealth.com/sauti/internal/reporting"
)

// ReportingFacts reads non-PII incident and dispatch-control aggregates in
// [from, to) for MoH Strategic Plan II reporting (role op_readonly, ADR-0046).
// Institutional ward/facility org-unit codes are resolved against the
// gazetteer version effective at each incident's T1, and responder counts
// reflect observed responder.arrived events by role.
func (s *Store) ReportingFacts(ctx context.Context, from, to time.Time) ([]reporting.IncidentRecord, []reporting.ControlEvent, error) {
	fromTS := pgtype.Timestamptz{Time: from.UTC(), Valid: true}
	toTS := pgtype.Timestamptz{Time: to.UTC(), Valid: true}
	incRows, err := s.q.ListReportingIncidents(ctx, opdb.ListReportingIncidentsParams{FromAt: fromTS, ToAt: toTS})
	if err != nil {
		return nil, nil, fmt.Errorf("opstore: reporting incidents: %w", err)
	}
	recs := make([]reporting.IncidentRecord, 0, len(incRows))
	for _, r := range incRows {
		var byRole map[string]int
		if r.VhtAttended > 0 || r.TransporterAttended > 0 {
			byRole = map[string]int{}
			if r.VhtAttended > 0 {
				byRole["vht"] = int(r.VhtAttended)
			}
			if r.TransporterAttended > 0 {
				byRole["transporter"] = int(r.TransporterAttended)
			}
		}
		recs = append(recs, reporting.IncidentRecord{
			State:               incident.State(r.State),
			Severity:            incident.Severity(r.Severity),
			Category:            r.Category,
			AgeBand:             r.AgeBand,
			Ward:                r.Ward,
			WardOrgUnit:         r.WardOrgUnit,
			DestinationFacility: r.DestinationFacility,
			FacilityOrgUnit:     r.FacilityOrgUnit,
			FacilityMFLCode:     r.FacilityMflCode,
			TransportMode:       reporting.TransportUnknown,
			T1:                  r.T1.Time.UTC(),
			T2:                  tsOpt(r.T2),
			T3:                  tsOpt(r.T3),
			T4:                  tsOpt(r.T4),
			T5:                  tsOpt(r.T5),
			T6:                  tsOpt(r.T6),
			T7:                  tsOpt(r.T7),
			Escalated:           r.Escalated,
			Flags:               r.Flags,
			AbsorbedCount:       int(r.AbsorbedCount),
			RespondersByRole:    byRole,
		})
	}
	ctlRows, err := s.q.ListReportingControlEvents(ctx, opdb.ListReportingControlEventsParams{FromAt: fromTS, ToAt: toTS})
	if err != nil {
		return nil, nil, fmt.Errorf("opstore: reporting control events: %w", err)
	}
	ctls := make([]reporting.ControlEvent, 0, len(ctlRows))
	for _, c := range ctlRows {
		ctls = append(ctls, reporting.ControlEvent{Action: c.Action, At: c.RecordedAt.Time.UTC()})
	}
	return recs, ctls, nil
}
