-- Assignment release, coordinator close, DPPA s.27 reconsideration, and the
-- DPPA s.23 immediate-notification clock (F-75; ADR-0055 / ADR-0056).
--
-- F-75: op.assignments.released_at was declared in 0015 and never written, so
-- a busy responder stayed busy after a final field status or close and the
-- pool shrank. A trigger writes released_at; BusyResponders keeps its
-- released_at IS NULL filter; DispatchAssignments drops that filter so a
-- released role stays Assigned and the planner never re-alerts it.
--
-- Final field status defaults (M3 plan, flagged for the PI): T6
-- responder.departed releases the VHT; T7 responder.at_facility releases
-- the transporter. This migration does not invent Tool 2 clinical codes.

CREATE FUNCTION op.release_assignments_on_event() RETURNS trigger
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
BEGIN
    IF NEW.type = 'incident.closed' THEN
        UPDATE op.assignments a
           SET released_at = NEW.recorded_at
         WHERE a.incident_id = NEW.incident_id AND a.released_at IS NULL;
        PERFORM op.wake_open_dispatch();
    ELSIF NEW.type = 'responder.departed' THEN
        UPDATE op.assignments a
           SET released_at = NEW.recorded_at
         WHERE a.incident_id = NEW.incident_id AND a.role = 'vht' AND a.released_at IS NULL;
        PERFORM op.wake_open_dispatch();
    ELSIF NEW.type = 'responder.at_facility' THEN
        UPDATE op.assignments a
           SET released_at = NEW.recorded_at
         WHERE a.incident_id = NEW.incident_id AND a.role = 'transporter' AND a.released_at IS NULL;
        PERFORM op.wake_open_dispatch();
    END IF;
    RETURN NEW;
END
$$;

REVOKE ALL ON FUNCTION op.release_assignments_on_event() FROM PUBLIC;

CREATE TRIGGER incident_events_release_assignments
    AFTER INSERT ON op.incident_events
    FOR EACH ROW
    WHEN (NEW.type IN ('incident.closed', 'responder.departed', 'responder.at_facility'))
    EXECUTE FUNCTION op.release_assignments_on_event();

-- Field status for intake and IVR. The responder must hold the accepted
-- assignment on the incident. Tool 2 codes are not recorded here.
CREATE FUNCTION op.record_field_status(
    p_incident uuid, p_responder uuid, p_status text, p_facility text, p_idem text
) RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_role   text;
    v_type   text;
    v_payload jsonb;
    v_logic  text;
    v_state  text;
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
    SELECT i.logic_version INTO v_logic FROM op.incidents i WHERE i.id = p_incident;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown incident %', p_incident USING ERRCODE = 'SA404';
    END IF;
    v_type := CASE p_status
        WHEN 'arrived' THEN 'responder.arrived'
        WHEN 'departed' THEN 'responder.departed'
        ELSE 'responder.at_facility'
    END;
    IF p_status = 'at_facility' THEN
        IF coalesce(trim(p_facility), '') = '' THEN
            PERFORM op.reject('at_facility requires a facility code');
        END IF;
        v_payload := jsonb_build_object('facility', trim(p_facility), 'role', v_role, 'responder', p_responder);
    ELSIF p_status = 'arrived' THEN
        v_payload := jsonb_build_object('role', v_role, 'responder', p_responder);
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

-- Coordinator close: stand down pending alerts, append incident.closed as
-- staff, release remaining assignments (trigger). Reason is a closed code,
-- never clinical Tool 2 wording.
CREATE FUNCTION op.close_incident_console(p_incident uuid, p_reason text, p_staff uuid)
RETURNS text
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_reason text := coalesce(nullif(trim(p_reason), ''), 'coordinator_closed');
    v_state  text;
    v_logic  text;
    v_alert  uuid;
    v_at     timestamptz := clock_timestamp();
    v_round  int;
BEGIN
    IF NOT pg_has_role(session_user, 'op_console', 'MEMBER') THEN
        RAISE EXCEPTION 'only the console closes an incident' USING ERRCODE = 'SA403';
    END IF;
    IF p_staff IS NULL THEN
        PERFORM op.reject('closing an incident requires staff identity');
    END IF;
    IF v_reason !~ '^[a-z][a-z0-9_.-]{0,63}$' THEN
        PERFORM op.reject('invalid close reason');
    END IF;
    IF v_reason NOT IN ('coordinator_closed', 'completed') THEN
        PERFORM op.reject('close reason is coordinator_closed or completed');
    END IF;
    SELECT i.state, i.logic_version INTO v_state, v_logic
      FROM op.incidents i WHERE i.id = p_incident FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown incident %', p_incident USING ERRCODE = 'SA404';
    END IF;
    IF v_state = 'closed' THEN
        RETURN 'closed';
    END IF;
    IF v_state = 'merged' THEN
        PERFORM op.reject('a merged call is closed on its survivor');
    END IF;
    FOR v_round IN 1..8 LOOP
        FOR v_alert IN
            SELECT a.id FROM op.alerts a
             WHERE a.incident_id = p_incident AND a.outcome = 'pending'
        LOOP
            PERFORM op.close_alert(v_alert, 'stood_down');
        END LOOP;
        BEGIN
            SELECT e.new_state INTO v_state
              FROM op.append_incident_event(
                  p_incident, 0, 'incident.closed',
                  jsonb_build_object('reason', v_reason),
                  'staff', p_staff, 'close:' || p_incident, v_logic) e;
            PERFORM op.enqueue_console_audit(
                p_incident, v_at, 'incident.closed', p_incident, p_staff,
                jsonb_build_object('reason', v_reason));
            RETURN v_state;
        EXCEPTION
            WHEN SQLSTATE 'SA422' THEN
                IF v_round = 8 THEN
                    RAISE;
                END IF;
        END;
    END LOOP;
    PERFORM op.reject('stand down the alerts in flight before closing');
    RETURN v_state;
END
$$;

REVOKE ALL ON FUNCTION op.close_incident_console(uuid, text, uuid) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION op.close_incident_console(uuid, text, uuid) TO op_console;

-- DPPA s.27: a software path to record a request for human reconsideration
-- of an automated decision. Whether Tool 1 triage is "solely" automated
-- remains a DPO decision (D-2); this path does not invent that policy.
ALTER TABLE op.dsr_requests DROP CONSTRAINT dsr_requests_request_type_check;
ALTER TABLE op.dsr_requests
    ADD CONSTRAINT dsr_requests_request_type_check
    CHECK (request_type IN ('access', 'rectification', 'erasure', 'withdrawal', 'objection', 'reconsideration'));

CREATE OR REPLACE FUNCTION op.create_dsr_request(
    p_request_type text, p_incident uuid, p_subject_ref text, p_staff uuid
) RETURNS op.dsr_requests
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_row op.dsr_requests%ROWTYPE;
    v_at  timestamptz := clock_timestamp();
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('DSR creation requires staff identity');
    END IF;
    IF p_request_type IS NULL OR p_request_type NOT IN (
        'access', 'rectification', 'erasure', 'withdrawal', 'objection', 'reconsideration'
    ) THEN
        PERFORM op.reject('invalid DSR request type');
    END IF;
    IF p_subject_ref IS NULL OR p_subject_ref !~ '^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}$' THEN
        PERFORM op.reject('invalid opaque subject_ref');
    END IF;
    IF p_incident IS NOT NULL THEN
        PERFORM 1 FROM op.incidents i WHERE i.id = p_incident;
        IF NOT FOUND THEN
            RAISE EXCEPTION 'unknown incident %', p_incident USING ERRCODE = 'SA404';
        END IF;
    END IF;
    INSERT INTO op.dsr_requests (request_type, status, incident_id, subject_ref, received_at, due_at, staff_id, updated_at)
    VALUES (p_request_type, 'received', p_incident, p_subject_ref, v_at, v_at + interval '14 days', p_staff, v_at)
    RETURNING * INTO v_row;
    PERFORM op.enqueue_console_audit(v_row.id, v_at, 'dsr.created', p_incident, p_staff,
                                     jsonb_build_object('request_type', p_request_type));
    RETURN v_row;
END
$$;

-- DPPA s.23: notification is due immediately on detection. R12's 24h/48h/72h/7d
-- clocks remain as internal ISP timers; due_immediate is the statutory clock.
ALTER TABLE op.breach_register ADD COLUMN due_immediate timestamptz;
UPDATE op.breach_register SET due_immediate = detected_at WHERE due_immediate IS NULL;
ALTER TABLE op.breach_register ALTER COLUMN due_immediate SET NOT NULL;

CREATE OR REPLACE FUNCTION op.record_breach(
    p_summary_code text, p_severity text, p_staff uuid
) RETURNS op.breach_register
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_row op.breach_register%ROWTYPE;
    v_at  timestamptz := clock_timestamp();
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('breach record requires staff identity');
    END IF;
    IF p_summary_code IS NULL OR p_summary_code !~ '^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}$' THEN
        PERFORM op.reject('invalid breach summary_code');
    END IF;
    IF p_severity IS NULL OR p_severity NOT IN ('low', 'medium', 'high', 'critical') THEN
        PERFORM op.reject('invalid breach severity');
    END IF;
    INSERT INTO op.breach_register (
        summary_code, severity, status, detected_at, due_immediate, due_24h, due_48h, due_72h, due_7d, owner_staff_id, updated_at
    )
    VALUES (
        p_summary_code, p_severity, 'open', v_at, v_at,
        v_at + interval '24 hours', v_at + interval '48 hours', v_at + interval '72 hours', v_at + interval '7 days',
        p_staff, v_at
    )
    RETURNING * INTO v_row;
    PERFORM op.enqueue_console_audit(v_row.id, v_at, 'breach.recorded', NULL, p_staff,
                                     jsonb_build_object('summary_code', p_summary_code, 'severity', p_severity));
    RETURN v_row;
END
$$;
