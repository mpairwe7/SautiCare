package opstore

import (
	"context"
	"fmt"
	"uuid"

	"sautihealth.com/sauti/internal/field"
)

// FieldStatuses returns the field statuses this responder has already
// recorded on the incident (op_intake, op_ivr).
func (s *Store) FieldStatuses(ctx context.Context, incidentID, responderID uuid.UUID) ([]field.Status, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT e.type FROM op.incident_events e
		 WHERE e.incident_id = $1
		   AND e.payload->>'responder' = $2
		   AND e.type IN ('responder.arrived', 'responder.departed', 'responder.at_facility')
		 ORDER BY e.seq`, incidentID, responderID.String())
	if err != nil {
		return nil, mapErr(err)
	}
	defer rows.Close()
	var out []field.Status
	for rows.Next() {
		var typ string
		if err := rows.Scan(&typ); err != nil {
			return nil, err
		}
		switch typ {
		case "responder.arrived":
			out = append(out, field.Arrived)
		case "responder.departed":
			out = append(out, field.Departed)
		case "responder.at_facility":
			out = append(out, field.AtFacility)
		}
	}
	return out, rows.Err()
}

// RecordFieldStatus writes arrived, departed or at_facility through
// op.record_field_status (0048).
func (s *Store) RecordFieldStatus(ctx context.Context, incidentID, responderID uuid.UUID, status field.Status, facility, idem string) (string, error) {
	var state string
	err := s.pool.QueryRow(ctx, `SELECT op.record_field_status($1, $2, $3, $4, $5)`,
		incidentID, responderID, string(status), facility, idem).Scan(&state)
	return state, mapErr(err)
}

// RecordFieldException flags cannot_find or withdrew_unsafe and escalates
// assigned_follow_up. It does not release the assignment.
func (s *Store) RecordFieldException(ctx context.Context, incidentID, responderID uuid.UUID, kind, idem string) (string, error) {
	var state string
	err := s.pool.QueryRow(ctx, `SELECT op.record_field_exception($1, $2, $3, $4)`,
		incidentID, responderID, kind, idem).Scan(&state)
	return state, mapErr(err)
}

// RecordPendingTool2 stores a pending_tool2_* code as an incident flag.
// Clinical Tool 2 wording is not accepted.
func (s *Store) RecordPendingTool2(ctx context.Context, incidentID, responderID uuid.UUID, code, idem string) (string, error) {
	if !field.ValidPendingTool2(code) {
		return "", fmt.Errorf("opstore: Tool 2 code %q is not a pending placeholder", code)
	}
	var state string
	err := s.pool.QueryRow(ctx, `SELECT op.record_pending_tool2($1, $2, $3, $4)`,
		incidentID, responderID, code, idem).Scan(&state)
	return state, mapErr(err)
}

// FlagImplausibleArrival flags an arrival faster than minSeconds per zone.
func (s *Store) FlagImplausibleArrival(ctx context.Context, incidentID, responderID uuid.UUID, minSeconds int) (bool, error) {
	var flagged bool
	err := s.pool.QueryRow(ctx, `SELECT op.flag_implausible_arrival($1, $2, $3)`,
		incidentID, responderID, minSeconds).Scan(&flagged)
	return flagged, mapErr(err)
}
