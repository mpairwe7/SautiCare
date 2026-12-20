ALTER TABLE op.responders
    ADD COLUMN certified_until    timestamptz,
    ADD COLUMN skills             text[] NOT NULL DEFAULT '{}'
        CHECK (array_position(skills, NULL) IS NULL AND NOT (skills && ARRAY['']::text[])),
    ADD COLUMN scope_of_practice  text NOT NULL DEFAULT ''
        CHECK (scope_of_practice = '' OR (scope_of_practice ~ '^[a-z][a-z0-9_.-]{0,63}$' AND scope_of_practice NOT LIKE '%no_medication%')),
    ADD COLUMN cadre_affiliation  text NOT NULL DEFAULT ''
        CHECK (cadre_affiliation IN ('', 'vht', 'transporter', 'urcs', 'chew', 'emt')),
    ADD CONSTRAINT responders_certified_until_after_start
        CHECK (certified_until IS NULL OR certified_at IS NULL OR certified_until > certified_at);

GRANT SELECT (certified_until, skills, scope_of_practice, cadre_affiliation)
    ON op.responders TO op_readonly;

CREATE OR REPLACE FUNCTION op.set_responder_gates(
    p_id uuid, p_certified_at timestamptz, p_insured_until timestamptz, p_kit_ok boolean, p_status text
) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
BEGIN
    UPDATE op.responders
       SET certified_at = p_certified_at,
           certified_until = CASE
               WHEN certified_until IS NOT NULL AND p_certified_at IS NOT NULL AND certified_until <= p_certified_at THEN NULL
               ELSE certified_until
           END,
           insured_until = p_insured_until,
           kit_ok = p_kit_ok,
           status = p_status,
           updated_at = clock_timestamp()
     WHERE id = p_id;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown responder %', p_id USING ERRCODE = 'SA404';
    END IF;
END
$$;

CREATE FUNCTION op.set_responder_qualifications(
    p_id uuid, p_certified_until timestamptz, p_skills text[], p_scope_of_practice text, p_cadre_affiliation text
) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_certified_at timestamptz;
    v_s            text;
    v_scope        text := coalesce(p_scope_of_practice, '');
    v_cadre        text := coalesce(p_cadre_affiliation, '');
BEGIN
    SELECT r.certified_at INTO v_certified_at FROM op.responders r WHERE r.id = p_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown responder %', p_id USING ERRCODE = 'SA404';
    END IF;
    IF p_certified_until IS NOT NULL AND v_certified_at IS NOT NULL AND p_certified_until <= v_certified_at THEN
        PERFORM op.reject('certified_until must be after certified_at');
    END IF;
    IF v_scope <> '' AND (v_scope !~ '^[a-z][a-z0-9_.-]{0,63}$' OR v_scope LIKE '%no_medication%') THEN
        PERFORM op.reject('invalid scope_of_practice');
    END IF;
    IF v_cadre NOT IN ('', 'vht', 'transporter', 'urcs', 'chew', 'emt') THEN
        PERFORM op.reject('invalid cadre_affiliation');
    END IF;
    IF p_skills IS NOT NULL THEN
        FOREACH v_s IN ARRAY p_skills LOOP
            IF v_s IS NULL OR v_s !~ '^[a-z][a-z0-9_.-]{0,63}$' THEN
                PERFORM op.reject('invalid skill code');
            END IF;
        END LOOP;
        IF cardinality(p_skills) <> (SELECT count(DISTINCT s) FROM unnest(p_skills) AS s) THEN
            PERFORM op.reject('duplicate skill code');
        END IF;
    END IF;
    UPDATE op.responders
       SET certified_until   = p_certified_until,
           skills            = coalesce(p_skills, '{}'),
           scope_of_practice = v_scope,
           cadre_affiliation = v_cadre,
           updated_at        = clock_timestamp()
     WHERE id = p_id;
END
$$;

REVOKE ALL ON FUNCTION op.set_responder_qualifications(uuid, timestamptz, text[], text, text) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION op.set_responder_qualifications(uuid, timestamptz, text[], text, text) TO op_console;

CREATE OR REPLACE FUNCTION op.responder_eligible_now(p_responder uuid) RETURNS boolean
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
    SELECT EXISTS (
        SELECT 1 FROM op.responders r
         WHERE r.id = p_responder AND r.status = 'active'
           AND r.certified_at IS NOT NULL AND r.certified_at <= clock_timestamp()
           AND (r.certified_until IS NULL OR r.certified_until > clock_timestamp())
           AND r.insured_until IS NOT NULL AND r.insured_until > clock_timestamp()
           AND r.kit_ok
           AND EXISTS (SELECT 1 FROM op.availability v WHERE v.responder_id = r.id AND v.period @> clock_timestamp()))
$$;

CREATE OR REPLACE FUNCTION op.issue_alert(p_incident uuid, p_responder uuid, p_role text, p_ring int, p_wave int, p_logic_version text)
RETURNS TABLE (alert_id uuid, sent_at timestamptz, duplicate boolean)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
#variable_conflict use_column
DECLARE
    v_a   op.alerts%ROWTYPE;
    v_r   op.responders%ROWTYPE;
    v_id  uuid := uuidv7();
    v_now timestamptz;
    v_ev  record;
BEGIN
    IF p_logic_version IS NULL THEN
        PERFORM op.reject('an alert carries the dispatch parameter version');
    END IF;
    PERFORM 1 FROM op.incidents i WHERE i.id = p_incident FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown incident %', p_incident USING ERRCODE = 'SA404';
    END IF;
    IF (SELECT c.suspended FROM op.dispatch_control c FOR SHARE) THEN
        PERFORM op.reject('dispatch is suspended');
    END IF;
    SELECT * INTO v_a FROM op.alerts a WHERE a.incident_id = p_incident AND a.responder_id = p_responder;
    IF FOUND THEN
        RETURN QUERY SELECT v_a.id, v_a.sent_at, true;
        RETURN;
    END IF;
    SELECT * INTO v_r FROM op.responders r WHERE r.id = p_responder FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown responder %', p_responder USING ERRCODE = 'SA404';
    END IF;
    v_now := clock_timestamp();
    IF v_r.role <> p_role THEN
        PERFORM op.reject('the alert role does not match the responder');
    END IF;
    IF v_r.status <> 'active' OR v_r.certified_at IS NULL OR v_r.certified_at > v_now
       OR (v_r.certified_until IS NOT NULL AND v_r.certified_until <= v_now)
       OR v_r.insured_until IS NULL OR v_r.insured_until <= v_now OR NOT v_r.kit_ok
       OR NOT EXISTS (SELECT 1 FROM op.availability v WHERE v.responder_id = p_responder AND v.period @> v_now) THEN
        PERFORM op.reject('the responder is not eligible now (gates or availability)');
    END IF;
    IF EXISTS (SELECT 1 FROM op.assignments s WHERE s.incident_id = p_incident AND s.role = p_role AND s.released_at IS NULL) THEN
        PERFORM op.reject('the role is already taken');
    END IF;
    IF EXISTS (SELECT 1 FROM op.assignments s JOIN op.incidents i ON i.id = s.incident_id
                WHERE s.responder_id = p_responder AND s.released_at IS NULL AND i.state NOT IN ('closed', 'merged')) THEN
        PERFORM op.reject('the responder is assigned to another incident');
    END IF;
    IF EXISTS (SELECT 1 FROM op.alerts a JOIN op.incidents i ON i.id = a.incident_id
                WHERE a.responder_id = p_responder AND a.outcome = 'pending' AND a.incident_id <> p_incident
                  AND i.state IN ('dispatching', 'assigned', 'on_scene')) THEN
        PERFORM op.reject('the responder holds an alert for another incident');
    END IF;
    SELECT * INTO v_ev FROM op.append_event_core(p_incident, NULL, 'alert.issued',
        jsonb_build_object('alert', v_id, 'responder', p_responder, 'role', p_role, 'ring', p_ring, 'wave', p_wave),
        'system', NULL, 'alert:' || p_responder, p_logic_version);
    INSERT INTO op.alerts (id, incident_id, responder_id, role, ring, wave, sent_at, logic_version)
    VALUES (v_id, p_incident, p_responder, p_role, p_ring, p_wave, v_ev.recorded_at, p_logic_version);
    RETURN QUERY SELECT v_id, v_ev.recorded_at, false;
END
$$;

CREATE OR REPLACE FUNCTION op.accept_alert(p_alert uuid, p_responder uuid)
RETURNS TABLE (result text, incident_id uuid, role text)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
#variable_conflict use_column
DECLARE
    v_l  record;
    v_a  op.alerts%ROWTYPE;
    v_r  op.responders%ROWTYPE;
    v_ev record;
BEGIN
    SELECT * INTO v_l FROM op.lock_alert(p_alert);
    v_a := v_l.a;
    IF v_a.responder_id <> p_responder THEN
        RAISE EXCEPTION 'alert % belongs to another responder', p_alert USING ERRCODE = 'SA403';
    END IF;
    SELECT * INTO v_r FROM op.responders r WHERE r.id = p_responder FOR NO KEY UPDATE;
    IF v_a.outcome = 'accepted' THEN
        RETURN QUERY SELECT 'accepted'::text, v_a.incident_id, v_a.role;
        RETURN;
    END IF;
    IF v_l.state NOT IN ('dispatching', 'assigned', 'on_scene') THEN
        RETURN QUERY SELECT 'closed'::text, v_a.incident_id, v_a.role;
        RETURN;
    END IF;
    IF v_r.certified_until IS NOT NULL AND v_r.certified_until <= clock_timestamp() THEN
        RETURN QUERY SELECT 'ineligible'::text, v_a.incident_id, v_a.role;
        RETURN;
    END IF;
    IF EXISTS (SELECT 1 FROM op.assignments s WHERE s.incident_id = v_a.incident_id AND s.role = v_a.role AND s.released_at IS NULL) THEN
        RETURN QUERY SELECT 'already_taken'::text, v_a.incident_id, v_a.role;
        RETURN;
    END IF;
    IF EXISTS (SELECT 1 FROM op.assignments s JOIN op.incidents i ON i.id = s.incident_id
                WHERE s.responder_id = p_responder AND s.released_at IS NULL AND i.state NOT IN ('closed', 'merged')) THEN
        RETURN QUERY SELECT 'already_assigned'::text, v_a.incident_id, v_a.role;
        RETURN;
    END IF;
    SELECT * INTO v_ev FROM op.append_event_core(v_a.incident_id, NULL, 'responder.accepted',
        jsonb_build_object('alert', v_a.id, 'responder', v_a.responder_id, 'role', v_a.role),
        'responder', NULL, 'accept:' || v_a.id, v_a.logic_version);
    UPDATE op.alerts x SET outcome = 'accepted', decline_reason = NULL,
                           responded_at = v_ev.recorded_at, closed_at = v_ev.recorded_at
     WHERE x.id = v_a.id;
    INSERT INTO op.assignments (incident_id, role, responder_id, alert_id, accepted_at)
    VALUES (v_a.incident_id, v_a.role, v_a.responder_id, v_a.id, v_ev.recorded_at);
    PERFORM op.wake_dispatch(v_a.incident_id);
    RETURN QUERY SELECT 'accepted'::text, v_a.incident_id, v_a.role;
END
$$;
