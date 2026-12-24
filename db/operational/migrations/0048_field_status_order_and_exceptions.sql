-- Field status order, cannot-find and unsafe withdrawal (M3 remaining;
-- ADR-0058). No new table: the DPO has not signed a new record kind.
-- Tool 2 codes stay pending placeholders. T5/T6/T7 stay first-wins on the
-- existing events. A flag never moves a T-time.

CREATE OR REPLACE FUNCTION op.record_field_status(
    p_incident uuid, p_responder uuid, p_status text, p_facility text, p_idem text
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_role     text;
    v_type     text;
    v_payload  jsonb;
    v_logic    text;
    v_state    text;
    v_arrived  boolean;
    v_departed boolean;
BEGIN
    IF p_status NOT IN ('arrived', 'departed', 'at_facility') THEN
        PERFORM op.reject('field status is arrived, departed or at_facility');
    END IF;
    IF p_idem IS NULL OR p_idem = '' THEN
        PERFORM op.reject('field status requires an idempotency key');
    END IF;
    SELECT a.role INTO v_role
      FROM op.assignments a
     WHERE a.incident_id = p_incident AND a.responder_id = p_responder
     ORDER BY a.accepted_at DESC
     LIMIT 1;
    IF v_role IS NULL THEN
        RAISE EXCEPTION 'responder % is not assigned to incident %', p_responder, p_incident
            USING ERRCODE = 'SA422';
    END IF;
    IF v_role = 'vht' AND p_status <> 'arrived' THEN
        PERFORM op.reject('a VHT records arrival only');
    END IF;
    SELECT i.state, i.logic_version INTO v_state, v_logic FROM op.incidents i WHERE i.id = p_incident;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown incident %', p_incident USING ERRCODE = 'SA404';
    END IF;
    IF v_state IN ('closed', 'merged') THEN
        PERFORM op.reject('field status on a closed or merged incident');
    END IF;
    v_type := CASE p_status
        WHEN 'arrived' THEN 'responder.arrived'
        WHEN 'departed' THEN 'responder.departed'
        ELSE 'responder.at_facility'
    END;
    -- A retried callback after the first write returns the current state.
    IF EXISTS (
        SELECT 1 FROM op.incident_events e
         WHERE e.incident_id = p_incident
           AND e.type = v_type
           AND e.payload->>'responder' = p_responder::text
    ) THEN
        RETURN v_state;
    END IF;
    SELECT EXISTS (
        SELECT 1 FROM op.incident_events e
         WHERE e.incident_id = p_incident AND e.type = 'responder.arrived'
           AND e.payload->>'responder' = p_responder::text
    ) INTO v_arrived;
    SELECT EXISTS (
        SELECT 1 FROM op.incident_events e
         WHERE e.incident_id = p_incident AND e.type = 'responder.departed'
           AND e.payload->>'responder' = p_responder::text
    ) INTO v_departed;
    IF p_status = 'departed' AND NOT v_arrived THEN
        PERFORM op.reject('departed requires arrived first');
    END IF;
    IF p_status = 'at_facility' AND NOT v_departed THEN
        PERFORM op.reject('at_facility requires departed first');
    END IF;
    IF p_status = 'at_facility' THEN
        IF coalesce(trim(p_facility), '') = '' THEN
            PERFORM op.reject('at_facility requires a facility code');
        END IF;
        v_payload := jsonb_build_object('facility', trim(p_facility), 'role', v_role, 'responder', p_responder);
    ELSE
        v_payload := jsonb_build_object('role', v_role, 'responder', p_responder);
    END IF;
    SELECT e.new_state INTO v_state
      FROM op.append_incident_event(p_incident, 0, v_type, v_payload, 'system', NULL, p_idem, v_logic) e;
    RETURN v_state;
END
$$;

REVOKE ALL ON FUNCTION op.record_field_status(uuid, uuid, text, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION op.record_field_status(uuid, uuid, text, text, text) TO op_intake, op_ivr;

-- cannot_find and withdrew_unsafe flag the incident and escalate. They do
-- not invent Tool 2 codes and they do not release the assignment (O17).
CREATE FUNCTION op.record_field_exception(
    p_incident uuid, p_responder uuid, p_kind text, p_idem text
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_role  text;
    v_state text;
    v_logic text;
    v_flag  text;
BEGIN
    IF p_kind NOT IN ('cannot_find', 'withdrew_unsafe') THEN
        PERFORM op.reject('field exception is cannot_find or withdrew_unsafe');
    END IF;
    IF p_idem IS NULL OR p_idem = '' THEN
        PERFORM op.reject('field exception requires an idempotency key');
    END IF;
    SELECT a.role INTO v_role
      FROM op.assignments a
     WHERE a.incident_id = p_incident AND a.responder_id = p_responder
     ORDER BY a.accepted_at DESC
     LIMIT 1;
    IF v_role IS NULL THEN
        RAISE EXCEPTION 'responder % is not assigned to incident %', p_responder, p_incident
            USING ERRCODE = 'SA422';
    END IF;
    SELECT i.state, i.logic_version INTO v_state, v_logic FROM op.incidents i WHERE i.id = p_incident;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown incident %', p_incident USING ERRCODE = 'SA404';
    END IF;
    IF v_state IN ('closed', 'merged') THEN
        PERFORM op.reject('field exception on a closed or merged incident');
    END IF;
    v_flag := CASE p_kind WHEN 'cannot_find' THEN 'cannot_find' ELSE 'scene_unsafe' END;
    PERFORM op.append_incident_event(
        p_incident, 0, 'incident.flagged',
        jsonb_build_object('flag', v_flag),
        'system', NULL, p_idem || ':flag', v_logic);
    PERFORM op.append_incident_event(
        p_incident, 0, 'incident.escalated',
        jsonb_build_object('reason', 'assigned_follow_up', 'role', v_role),
        'system', NULL, p_idem || ':esc', v_logic);
    RETURN v_state;
END
$$;

REVOKE ALL ON FUNCTION op.record_field_exception(uuid, uuid, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION op.record_field_exception(uuid, uuid, text, text) TO op_intake, op_ivr;

-- Pending Tool 2 codes only. Clinical wording is not invented here.
CREATE FUNCTION op.record_pending_tool2(
    p_incident uuid, p_responder uuid, p_code text, p_idem text
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_role  text;
    v_state text;
    v_logic text;
BEGIN
    IF p_code IS NULL OR p_code !~ '^pending_tool2_[a-z0-9_]{1,48}$' THEN
        PERFORM op.reject('Tool 2 code must stay pending_tool2_* until the clinical source arrives');
    END IF;
    IF p_idem IS NULL OR p_idem = '' THEN
        PERFORM op.reject('pending Tool 2 requires an idempotency key');
    END IF;
    SELECT a.role INTO v_role
      FROM op.assignments a
     WHERE a.incident_id = p_incident AND a.responder_id = p_responder
     ORDER BY a.accepted_at DESC
     LIMIT 1;
    IF v_role IS NULL THEN
        RAISE EXCEPTION 'responder % is not assigned to incident %', p_responder, p_incident
            USING ERRCODE = 'SA422';
    END IF;
    SELECT i.state, i.logic_version INTO v_state, v_logic FROM op.incidents i WHERE i.id = p_incident;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown incident %', p_incident USING ERRCODE = 'SA404';
    END IF;
    IF v_state IN ('closed', 'merged') THEN
        PERFORM op.reject('pending Tool 2 on a closed or merged incident');
    END IF;
    IF NOT EXISTS (
        SELECT 1 FROM op.incident_events e
         WHERE e.incident_id = p_incident AND e.type = 'responder.arrived'
           AND e.payload->>'responder' = p_responder::text
    ) THEN
        PERFORM op.reject('pending Tool 2 requires arrived first');
    END IF;
    PERFORM op.append_incident_event(
        p_incident, 0, 'incident.flagged',
        jsonb_build_object('flag', p_code),
        'system', NULL, p_idem, v_logic);
    RETURN v_state;
END
$$;

REVOKE ALL ON FUNCTION op.record_pending_tool2(uuid, uuid, text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION op.record_pending_tool2(uuid, uuid, text, text) TO op_intake, op_ivr;

-- Scenario 12: an implausible arrival is flagged. The flag never moves T5.
-- Distance 0 is never flagged. A responder or incident with no zone is not
-- flagged (never a false flag). The bound is inclusive.
CREATE FUNCTION op.flag_implausible_arrival(p_incident uuid, p_responder uuid, p_min_seconds int)
RETURNS boolean
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_accepted timestamptz;
    v_t5       timestamptz;
    v_state    text;
    v_logic    text;
    v_from_col int;
    v_from_row int;
    v_to_col   int;
    v_to_row   int;
    v_dist     int;
    v_elapsed  double precision;
    v_version  text;
BEGIN
    IF p_min_seconds IS NULL OR p_min_seconds <= 0 THEN
        PERFORM op.reject('min_per_zone must be positive');
    END IF;
    SELECT a.accepted_at INTO v_accepted
      FROM op.assignments a
     WHERE a.incident_id = p_incident AND a.responder_id = p_responder
     ORDER BY a.accepted_at DESC LIMIT 1;
    SELECT i.t5, i.state, i.logic_version, i.zone_col, i.zone_row
      INTO v_t5, v_state, v_logic, v_to_col, v_to_row
      FROM op.incidents i WHERE i.id = p_incident;
    IF v_accepted IS NULL OR v_t5 IS NULL OR v_to_col IS NULL OR v_to_row IS NULL THEN
        RETURN false;
    END IF;
    SELECT g.version INTO v_version
      FROM op.gazetteer_versions g
     ORDER BY g.loaded_at DESC
     LIMIT 1;
    SELECT s.zone_col, s.zone_row INTO v_from_col, v_from_row
      FROM op.responders r
      JOIN op.stages s ON s.id = r.stage AND s.version = v_version
     WHERE r.id = p_responder;
    IF v_from_col IS NULL OR v_from_row IS NULL THEN
        RETURN false;
    END IF;
    v_dist := GREATEST(abs(v_from_col - v_to_col), abs(v_from_row - v_to_row));
    IF v_dist = 0 THEN
        RETURN false;
    END IF;
    v_elapsed := EXTRACT(EPOCH FROM (v_t5 - v_accepted));
    IF v_elapsed >= (v_dist * p_min_seconds) THEN
        RETURN false;
    END IF;
    PERFORM op.append_incident_event(
        p_incident, 0, 'incident.flagged',
        jsonb_build_object('flag', 'implausible_arrival'),
        'system', NULL, 'implausible:' || p_incident || ':' || p_responder, v_logic);
    RETURN true;
END
$$;

REVOKE ALL ON FUNCTION op.flag_implausible_arrival(uuid, uuid, int) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION op.flag_implausible_arrival(uuid, uuid, int) TO op_intake, op_ivr;
