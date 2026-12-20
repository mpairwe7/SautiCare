CREATE TABLE op.reveal_log (
    id           uuid        PRIMARY KEY DEFAULT uuidv7(),
    incident_id  uuid        NOT NULL REFERENCES op.incidents (id),
    staff_id     uuid        NOT NULL,
    reason       text        NOT NULL CHECK (reason IN ('callback', 'safety_escalation', 'dsr_verification', 'legal_order')),
    revealed_at  timestamptz NOT NULL DEFAULT clock_timestamp(),
    payload_salt bytea       NOT NULL DEFAULT uuid_send(gen_random_uuid()) CHECK (octet_length(payload_salt) = 16)
);

CREATE INDEX reveal_log_incident ON op.reveal_log (incident_id, revealed_at DESC);

CREATE FUNCTION op.reveal_log_append_only() RETURNS trigger
LANGUAGE plpgsql
SET search_path = op, pg_temp
AS $$
BEGIN
    RAISE EXCEPTION 'op.reveal_log is append-only' USING ERRCODE = 'SA403';
END
$$;

CREATE TRIGGER reveal_log_append_only BEFORE UPDATE OR DELETE ON op.reveal_log
    FOR EACH ROW EXECUTE FUNCTION op.reveal_log_append_only();
CREATE TRIGGER reveal_log_no_truncate BEFORE TRUNCATE ON op.reveal_log
    FOR EACH STATEMENT EXECUTE FUNCTION op.reveal_log_append_only();

CREATE TABLE op.follow_ups (
    incident_id     uuid        PRIMARY KEY REFERENCES op.incidents (id),
    consent_status  text        NOT NULL DEFAULT 'pending'
        CHECK (consent_status IN ('pending', 'consented', 'guardian_permission', 'assent', 'declined', 'withdrawn', 'late_contact', 'waiver')),
    waiver_reason   text
        CHECK (waiver_reason IS NULL OR waiver_reason IN ('deceased', 'untraceable', 'unable_to_understand')),
    status          text        NOT NULL DEFAULT 'queued'
        CHECK (status IN ('queued', 'awaiting_consent', 'completed', 'untraceable', 'declined', 'withdrawn')),
    attempt_count   int         NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    late_contact    boolean     NOT NULL DEFAULT false,
    outcome_code    text        NOT NULL DEFAULT ''
        CHECK (outcome_code = '' OR outcome_code ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    last_attempt_at timestamptz,
    next_attempt_at timestamptz,
    updated_by      uuid        NOT NULL,
    updated_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    CONSTRAINT follow_ups_waiver_reason CHECK ((consent_status = 'waiver') = (waiver_reason IS NOT NULL))
);

CREATE TABLE op.dsr_requests (
    id              uuid        PRIMARY KEY DEFAULT uuidv7(),
    request_type    text        NOT NULL CHECK (request_type IN ('access', 'rectification', 'erasure', 'withdrawal', 'objection')),
    status          text        NOT NULL DEFAULT 'received'
        CHECK (status IN ('received', 'verifying', 'in_progress', 'completed', 'rejected')),
    incident_id     uuid        REFERENCES op.incidents (id),
    subject_ref     text        NOT NULL CHECK (subject_ref ~ '^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}$'),
    resolution_code text        NOT NULL DEFAULT ''
        CHECK (resolution_code = '' OR resolution_code ~ '^[a-z][a-z0-9_.-]{0,63}$'),
    received_at     timestamptz NOT NULL DEFAULT clock_timestamp(),
    due_at          timestamptz NOT NULL,
    resolved_at     timestamptz,
    staff_id        uuid        NOT NULL,
    updated_at      timestamptz NOT NULL DEFAULT clock_timestamp(),
    CHECK (due_at > received_at)
);

CREATE INDEX dsr_requests_open_due ON op.dsr_requests (due_at) WHERE status NOT IN ('completed', 'rejected');

CREATE TABLE op.breach_register (
    id                   uuid        PRIMARY KEY DEFAULT uuidv7(),
    summary_code         text        NOT NULL CHECK (summary_code ~ '^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,63}$'),
    severity             text        NOT NULL CHECK (severity IN ('low', 'medium', 'high', 'critical')),
    status               text        NOT NULL DEFAULT 'open'
        CHECK (status IN ('open', 'contained', 'notified_authority', 'notified_subjects', 'closed')),
    detected_at          timestamptz NOT NULL DEFAULT clock_timestamp(),
    due_24h              timestamptz NOT NULL,
    due_48h              timestamptz NOT NULL,
    due_72h              timestamptz NOT NULL,
    due_7d               timestamptz NOT NULL,
    contained_at         timestamptz,
    notified_authority_at timestamptz,
    notified_subjects_at timestamptz,
    closed_at            timestamptz,
    owner_staff_id       uuid        NOT NULL,
    updated_at           timestamptz NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX breach_register_open_due ON op.breach_register (due_24h) WHERE status <> 'closed';

CREATE TABLE op.console_sessions (
    id_hash      bytea       PRIMARY KEY CHECK (octet_length(id_hash) = 32),
    staff_id     uuid        NOT NULL,
    role         text        NOT NULL CHECK (role IN ('coordinator', 'dpo', 'pi', 'medical_director', 'readonly_observer')),
    display_name text        NOT NULL CHECK (display_name <> '' AND char_length(display_name) <= 128),
    dpop_jkt     text        NOT NULL DEFAULT '' CHECK (char_length(dpop_jkt) <= 128),
    created_at   timestamptz NOT NULL DEFAULT clock_timestamp(),
    last_seen_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at   timestamptz NOT NULL,
    CHECK (expires_at > created_at)
);

CREATE INDEX console_sessions_expires ON op.console_sessions (expires_at);

CREATE FUNCTION op.enqueue_console_audit(
    p_event_id uuid, p_at timestamptz, p_event_type text, p_incident uuid, p_staff uuid, p_payload jsonb
) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_entry uuid  := uuidv7();
    v_salt  bytea := uuid_send(gen_random_uuid());
BEGIN
    INSERT INTO op.outbox (id, topic, payload)
    VALUES (v_entry, 'audit', jsonb_build_object(
        'entry_id',       v_entry,
        'event_id',       p_event_id,
        'occurred_at',    p_at,
        'event_type',     p_event_type,
        'incident_id',    p_incident,
        'staff_id',       p_staff,
        'logic_version',  NULL,
        'payload_sha256', encode(sha256(v_salt || convert_to(coalesce(p_payload, '{}'::jsonb)::text, 'UTF8')), 'hex')));
END
$$;

CREATE FUNCTION op.reveal_caller_phone(p_incident uuid, p_reason text, p_staff uuid)
RETURNS TABLE (session_id uuid, phone_ct bytea, phone_key_id text, revealed_at timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_sess   op.sessions%ROWTYPE;
    v_rev_id uuid := uuidv7();
    v_at     timestamptz := clock_timestamp();
    v_salt   bytea;
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('phone reveal requires staff identity');
    END IF;
    IF p_reason IS NULL OR p_reason NOT IN ('callback', 'safety_escalation', 'dsr_verification', 'legal_order') THEN
        PERFORM op.reject('invalid phone reveal reason');
    END IF;
    PERFORM 1 FROM op.incidents i WHERE i.id = p_incident;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown incident %', p_incident USING ERRCODE = 'SA404';
    END IF;
    SELECT s.* INTO v_sess
      FROM op.sessions s
     WHERE s.incident_id = p_incident AND s.phone_ct IS NOT NULL AND s.phone_key_id IS NOT NULL
     ORDER BY s.started_at DESC, s.id DESC
     LIMIT 1;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'no sealed phone for incident %', p_incident USING ERRCODE = 'SA404';
    END IF;
    INSERT INTO op.reveal_log (id, incident_id, staff_id, reason, revealed_at)
    VALUES (v_rev_id, p_incident, p_staff, p_reason, v_at)
    RETURNING payload_salt INTO v_salt;
    INSERT INTO op.outbox (id, topic, payload)
    VALUES (v_rev_id, 'audit', jsonb_build_object(
        'entry_id',       v_rev_id,
        'event_id',       v_rev_id,
        'occurred_at',    v_at,
        'event_type',     'privacy.phone_revealed',
        'incident_id',    p_incident,
        'staff_id',       p_staff,
        'logic_version',  NULL,
        'payload_sha256', encode(sha256(v_salt || convert_to(jsonb_build_object('reason', p_reason)::text, 'UTF8')), 'hex')));
    RETURN QUERY SELECT v_sess.id, v_sess.phone_ct, v_sess.phone_key_id, v_at;
END
$$;

CREATE FUNCTION op.acknowledge_escalation_console(p_incident uuid, p_seq bigint, p_staff uuid) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_at      timestamptz := clock_timestamp();
    v_changed int := 0;
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('acknowledging an escalation requires staff identity');
    END IF;
    IF p_seq IS NULL OR p_seq <= 0 THEN
        PERFORM op.reject('acknowledgement sequence must be positive');
    END IF;
    PERFORM 1 FROM op.incidents i WHERE i.id = p_incident;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown incident %', p_incident USING ERRCODE = 'SA404';
    END IF;
    PERFORM 1 FROM op.incident_events e
     WHERE e.incident_id = p_incident AND e.seq = p_seq AND e.type = 'incident.escalated';
    IF NOT FOUND THEN
        PERFORM op.reject('sequence does not match an escalation on this incident');
    END IF;
    INSERT INTO op.coordinator_calls (incident_id, acked_seq, calls, last_call_at, acknowledged_at)
    VALUES (p_incident, p_seq, 0, NULL, v_at)
    ON CONFLICT (incident_id) DO UPDATE
        SET acked_seq       = EXCLUDED.acked_seq,
            calls           = 0,
            last_call_at    = NULL,
            acknowledged_at = v_at
        WHERE EXCLUDED.acked_seq > op.coordinator_calls.acked_seq;
    GET DIAGNOSTICS v_changed = ROW_COUNT;
    IF v_changed > 0 THEN
        PERFORM op.enqueue_console_audit(uuidv7(), v_at, 'escalation.acknowledged', p_incident, p_staff,
                                         jsonb_build_object('seq', p_seq));
    END IF;
END
$$;

CREATE FUNCTION op.upsert_followup_consent(
    p_incident uuid, p_consent_status text, p_waiver_reason text, p_staff uuid
) RETURNS op.follow_ups
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_prev op.follow_ups%ROWTYPE;
    v_row  op.follow_ups%ROWTYPE;
    v_at   timestamptz := clock_timestamp();
    v_st   text;
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('consent update requires staff identity');
    END IF;
    IF p_consent_status IS NULL OR p_consent_status NOT IN ('pending', 'consented', 'guardian_permission', 'assent', 'declined', 'withdrawn', 'late_contact', 'waiver') THEN
        PERFORM op.reject('invalid consent status');
    END IF;
    IF (p_consent_status = 'waiver') <> (p_waiver_reason IS NOT NULL AND p_waiver_reason <> '') THEN
        PERFORM op.reject('waiver requires an allowed reason and non-waiver must omit it');
    END IF;
    IF p_waiver_reason IS NOT NULL AND p_waiver_reason <> '' AND p_waiver_reason NOT IN ('deceased', 'untraceable', 'unable_to_understand') THEN
        PERFORM op.reject('invalid waiver reason');
    END IF;
    PERFORM 1 FROM op.incidents i WHERE i.id = p_incident FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown incident %', p_incident USING ERRCODE = 'SA404';
    END IF;
    SELECT * INTO v_prev FROM op.follow_ups f WHERE f.incident_id = p_incident FOR UPDATE;
    IF FOUND AND v_prev.consent_status = 'withdrawn' AND p_consent_status <> 'withdrawn' THEN
        PERFORM op.reject('withdrawn consent is terminal');
    END IF;
    v_st := CASE
        WHEN FOUND AND v_prev.status = 'completed' THEN 'completed'
        WHEN p_consent_status = 'withdrawn' THEN 'withdrawn'
        WHEN p_consent_status = 'declined' THEN 'declined'
        WHEN FOUND AND v_prev.status = 'declined' AND p_consent_status IN ('consented', 'guardian_permission', 'assent') THEN 'queued'
        WHEN FOUND THEN v_prev.status
        ELSE 'queued'
    END;
    INSERT INTO op.follow_ups (incident_id, consent_status, waiver_reason, status, updated_by, updated_at)
    VALUES (p_incident, p_consent_status, nullif(p_waiver_reason, ''), v_st, p_staff, v_at)
    ON CONFLICT (incident_id) DO UPDATE
        SET consent_status = EXCLUDED.consent_status,
            waiver_reason  = EXCLUDED.waiver_reason,
            status         = EXCLUDED.status,
            updated_by     = EXCLUDED.updated_by,
            updated_at     = EXCLUDED.updated_at
        WHERE op.follow_ups.consent_status <> 'withdrawn' OR EXCLUDED.consent_status = 'withdrawn'
    RETURNING * INTO v_row;
    IF NOT FOUND THEN
        PERFORM op.reject('withdrawn consent is terminal');
    END IF;
    PERFORM op.enqueue_console_audit(uuidv7(), v_at, 'consent.updated', p_incident, p_staff,
                                     jsonb_build_object('consent_status', p_consent_status, 'waiver_reason', nullif(p_waiver_reason, '')));
    RETURN v_row;
END
$$;

CREATE FUNCTION op.record_followup_attempt(
    p_incident uuid, p_outcome text, p_outcome_code text, p_staff uuid
) RETURNS op.follow_ups
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_t1   timestamptz;
    v_prev op.follow_ups%ROWTYPE;
    v_row  op.follow_ups%ROWTYPE;
    v_at   timestamptz := clock_timestamp();
    v_cs   text := 'pending';
    v_wr   text := NULL;
    v_att  int  := 0;
    v_st   text := 'queued';
    v_late boolean;
    v_code text := coalesce(p_outcome_code, '');
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('follow-up attempt requires staff identity');
    END IF;
    IF p_outcome IS NULL OR p_outcome NOT IN ('no_answer', 'reached', 'completed', 'declined') THEN
        PERFORM op.reject('invalid follow-up outcome');
    END IF;
    IF v_code <> '' AND v_code !~ '^[a-z][a-z0-9_.-]{0,63}$' THEN
        PERFORM op.reject('invalid outcome_code');
    END IF;
    SELECT i.t1 INTO v_t1 FROM op.incidents i WHERE i.id = p_incident FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown incident %', p_incident USING ERRCODE = 'SA404';
    END IF;
    SELECT * INTO v_prev FROM op.follow_ups f WHERE f.incident_id = p_incident FOR UPDATE;
    IF FOUND THEN
        v_cs  := v_prev.consent_status;
        v_wr  := v_prev.waiver_reason;
        v_att := v_prev.attempt_count;
        v_st  := v_prev.status;
    END IF;
    IF v_st IN ('withdrawn', 'completed', 'declined', 'untraceable') OR v_cs = 'withdrawn' THEN
        PERFORM op.reject('closed, untraceable, or withdrawn follow-up cannot be contacted');
    END IF;
    IF v_att >= 3 THEN
        PERFORM op.reject('maximum of 3 follow-up attempts already reached');
    END IF;
    IF p_outcome = 'completed' AND v_cs NOT IN ('consented', 'guardian_permission', 'assent') THEN
        PERFORM op.reject('consent must be granted before completing Tool 4 interview');
    END IF;
    v_att  := v_att + 1;
    v_late := (v_at - v_t1) > interval '48 hours';
    v_st := CASE p_outcome
        WHEN 'completed' THEN 'completed'
        WHEN 'declined' THEN 'declined'
        WHEN 'reached' THEN CASE
            WHEN v_att >= 3 THEN 'untraceable'
            WHEN v_cs IN ('consented', 'guardian_permission', 'assent') THEN 'queued'
            ELSE 'awaiting_consent'
        END
        WHEN 'no_answer' THEN CASE WHEN v_att >= 3 THEN 'untraceable' ELSE 'queued' END
    END;
    INSERT INTO op.follow_ups (
        incident_id, consent_status, waiver_reason, status, attempt_count, late_contact, outcome_code,
        last_attempt_at, next_attempt_at, updated_by, updated_at
    )
    VALUES (
        p_incident, v_cs, v_wr, v_st, v_att, v_late, v_code,
        v_at, CASE WHEN v_st IN ('queued', 'awaiting_consent') THEN v_at + interval '4 hours' ELSE NULL END, p_staff, v_at
    )
    ON CONFLICT (incident_id) DO UPDATE
        SET status          = EXCLUDED.status,
            attempt_count   = EXCLUDED.attempt_count,
            late_contact    = op.follow_ups.late_contact OR EXCLUDED.late_contact,
            outcome_code    = CASE WHEN EXCLUDED.outcome_code <> '' THEN EXCLUDED.outcome_code ELSE op.follow_ups.outcome_code END,
            last_attempt_at = EXCLUDED.last_attempt_at,
            next_attempt_at = EXCLUDED.next_attempt_at,
            updated_by      = EXCLUDED.updated_by,
            updated_at      = EXCLUDED.updated_at
    RETURNING * INTO v_row;
    PERFORM op.enqueue_console_audit(uuidv7(), v_at, 'followup.attempted', p_incident, p_staff,
                                     jsonb_build_object('outcome', p_outcome, 'attempt', v_att, 'late_contact', v_late));
    RETURN v_row;
END
$$;

CREATE FUNCTION op.create_dsr_request(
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
    IF p_request_type IS NULL OR p_request_type NOT IN ('access', 'rectification', 'erasure', 'withdrawal', 'objection') THEN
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

CREATE FUNCTION op.advance_dsr_request(
    p_id uuid, p_status text, p_resolution_code text, p_staff uuid
) RETURNS op.dsr_requests
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_prev op.dsr_requests%ROWTYPE;
    v_row  op.dsr_requests%ROWTYPE;
    v_at   timestamptz := clock_timestamp();
    v_code text := coalesce(p_resolution_code, '');
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('DSR update requires staff identity');
    END IF;
    IF v_code <> '' AND v_code !~ '^[a-z][a-z0-9_.-]{0,63}$' THEN
        PERFORM op.reject('invalid resolution_code');
    END IF;
    SELECT * INTO v_prev FROM op.dsr_requests d WHERE d.id = p_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown DSR %', p_id USING ERRCODE = 'SA404';
    END IF;
    IF v_prev.status IN ('completed', 'rejected') THEN
        PERFORM op.reject('DSR is already closed');
    END IF;
    IF NOT (
        (v_prev.status = 'received'    AND p_status IN ('verifying', 'in_progress', 'rejected')) OR
        (v_prev.status = 'verifying'   AND p_status IN ('in_progress', 'rejected')) OR
        (v_prev.status = 'in_progress' AND p_status IN ('completed', 'rejected'))
    ) THEN
        PERFORM op.reject('illegal DSR transition');
    END IF;
    UPDATE op.dsr_requests
       SET status          = p_status,
           resolution_code = CASE WHEN v_code <> '' THEN v_code ELSE resolution_code END,
           resolved_at     = CASE WHEN p_status IN ('completed', 'rejected') THEN v_at ELSE NULL END,
           staff_id        = p_staff,
           updated_at      = v_at
     WHERE id = p_id
     RETURNING * INTO v_row;
    PERFORM op.enqueue_console_audit(uuidv7(), v_at, 'dsr.updated', v_row.incident_id, p_staff,
                                     jsonb_build_object('status', p_status, 'resolution_code', v_code));
    RETURN v_row;
END
$$;

CREATE FUNCTION op.record_breach(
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
        summary_code, severity, status, detected_at, due_24h, due_48h, due_72h, due_7d, owner_staff_id, updated_at
    )
    VALUES (
        p_summary_code, p_severity, 'open', v_at,
        v_at + interval '24 hours', v_at + interval '48 hours', v_at + interval '72 hours', v_at + interval '7 days',
        p_staff, v_at
    )
    RETURNING * INTO v_row;
    PERFORM op.enqueue_console_audit(v_row.id, v_at, 'breach.recorded', NULL, p_staff,
                                     jsonb_build_object('summary_code', p_summary_code, 'severity', p_severity));
    RETURN v_row;
END
$$;

CREATE FUNCTION op.update_breach_stage(p_id uuid, p_status text, p_staff uuid) RETURNS op.breach_register
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_prev op.breach_register%ROWTYPE;
    v_row  op.breach_register%ROWTYPE;
    v_at   timestamptz := clock_timestamp();
    v_from int;
    v_to   int;
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('breach update requires staff identity');
    END IF;
    SELECT * INTO v_prev FROM op.breach_register b WHERE b.id = p_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown breach %', p_id USING ERRCODE = 'SA404';
    END IF;
    v_from := CASE v_prev.status
        WHEN 'open' THEN 0 WHEN 'contained' THEN 1 WHEN 'notified_authority' THEN 2
        WHEN 'notified_subjects' THEN 3 WHEN 'closed' THEN 4 ELSE -1 END;
    v_to := CASE p_status
        WHEN 'open' THEN 0 WHEN 'contained' THEN 1 WHEN 'notified_authority' THEN 2
        WHEN 'notified_subjects' THEN 3 WHEN 'closed' THEN 4 ELSE -1 END;
    IF v_to IS NULL OR v_to <= v_from OR v_from = 4 THEN
        PERFORM op.reject('illegal breach transition');
    END IF;
    UPDATE op.breach_register
       SET status                = p_status,
           contained_at          = CASE WHEN p_status = 'contained' THEN coalesce(contained_at, v_at) ELSE contained_at END,
           notified_authority_at = CASE WHEN p_status = 'notified_authority' THEN coalesce(notified_authority_at, v_at) ELSE notified_authority_at END,
           notified_subjects_at  = CASE WHEN p_status = 'notified_subjects' THEN coalesce(notified_subjects_at, v_at) ELSE notified_subjects_at END,
           closed_at             = CASE WHEN p_status = 'closed' THEN coalesce(closed_at, v_at) ELSE closed_at END,
           owner_staff_id        = p_staff,
           updated_at            = v_at
     WHERE id = p_id
     RETURNING * INTO v_row;
    PERFORM op.enqueue_console_audit(uuidv7(), v_at, 'breach.updated', NULL, p_staff,
                                     jsonb_build_object('status', p_status));
    RETURN v_row;
END
$$;

CREATE FUNCTION op.upsert_console_session(
    p_id_hash bytea, p_staff_id uuid, p_role text, p_display_name text, p_dpop_jkt text, p_expires_at timestamptz
) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_existing uuid;
BEGIN
    DELETE FROM op.console_sessions WHERE expires_at <= clock_timestamp();
    SELECT staff_id INTO v_existing FROM op.console_sessions WHERE id_hash = p_id_hash FOR UPDATE;
    IF FOUND THEN
        IF v_existing <> p_staff_id THEN
            RAISE EXCEPTION 'console session hash belongs to another staff member' USING ERRCODE = 'SA409';
        END IF;
        UPDATE op.console_sessions
           SET last_seen_at = clock_timestamp(),
               expires_at   = p_expires_at
         WHERE id_hash = p_id_hash;
        RETURN;
    END IF;
    INSERT INTO op.console_sessions (id_hash, staff_id, role, display_name, dpop_jkt, expires_at)
    VALUES (p_id_hash, p_staff_id, p_role, p_display_name, coalesce(p_dpop_jkt, ''), p_expires_at);
END
$$;

CREATE FUNCTION op.lookup_console_session(p_id_hash bytea)
RETURNS TABLE (staff_id uuid, role text, display_name text, dpop_jkt text, expires_at timestamptz)
LANGUAGE sql STABLE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
    SELECT s.staff_id, s.role, s.display_name, s.dpop_jkt, s.expires_at
      FROM op.console_sessions s
     WHERE s.id_hash = p_id_hash AND s.expires_at > clock_timestamp();
$$;

CREATE FUNCTION op.delete_console_session(p_id_hash bytea) RETURNS void
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
    DELETE FROM op.console_sessions WHERE id_hash = p_id_hash;
$$;

REVOKE ALL ON FUNCTION
    op.enqueue_console_audit(uuid, timestamptz, text, uuid, uuid, jsonb),
    op.reveal_caller_phone(uuid, text, uuid),
    op.acknowledge_escalation_console(uuid, bigint, uuid),
    op.upsert_followup_consent(uuid, text, text, uuid),
    op.record_followup_attempt(uuid, text, text, uuid),
    op.create_dsr_request(text, uuid, text, uuid),
    op.advance_dsr_request(uuid, text, text, uuid),
    op.record_breach(text, text, uuid),
    op.update_breach_stage(uuid, text, uuid),
    op.upsert_console_session(bytea, uuid, text, text, text, timestamptz),
    op.lookup_console_session(bytea),
    op.delete_console_session(bytea)
FROM PUBLIC;

GRANT EXECUTE ON FUNCTION
    op.reveal_caller_phone(uuid, text, uuid),
    op.acknowledge_escalation_console(uuid, bigint, uuid),
    op.upsert_followup_consent(uuid, text, text, uuid),
    op.record_followup_attempt(uuid, text, text, uuid),
    op.create_dsr_request(text, uuid, text, uuid),
    op.advance_dsr_request(uuid, text, text, uuid),
    op.record_breach(text, text, uuid),
    op.update_breach_stage(uuid, text, uuid),
    op.upsert_console_session(bytea, uuid, text, text, text, timestamptz),
    op.lookup_console_session(bytea),
    op.delete_console_session(bytea)
TO op_console;

CREATE TABLE op.availability_clock (
    id         boolean     PRIMARY KEY DEFAULT true CHECK (id),
    version    bigint      NOT NULL DEFAULT 0,
    changed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);

INSERT INTO op.availability_clock (id, version, changed_at) VALUES (true, 0, clock_timestamp());

CREATE FUNCTION op.bump_availability_clock() RETURNS trigger
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
BEGIN
    UPDATE op.availability_clock
       SET version = version + 1,
           changed_at = greatest(changed_at + interval '1 microsecond', clock_timestamp())
     WHERE id = true;
    RETURN NULL;
END
$$;

CREATE TRIGGER trg_availability_clock_ins
    AFTER INSERT ON op.availability
    FOR EACH ROW EXECUTE FUNCTION op.bump_availability_clock();

CREATE TRIGGER trg_availability_clock_upd
    AFTER UPDATE ON op.availability
    FOR EACH ROW
    WHEN (OLD.period IS DISTINCT FROM NEW.period OR OLD.source IS DISTINCT FROM NEW.source OR OLD.responder_id IS DISTINCT FROM NEW.responder_id)
    EXECUTE FUNCTION op.bump_availability_clock();

CREATE TRIGGER trg_availability_clock_del
    AFTER DELETE ON op.availability
    FOR EACH ROW EXECUTE FUNCTION op.bump_availability_clock();

GRANT SELECT ON op.reveal_log, op.follow_ups, op.dsr_requests, op.breach_register,
                op.coordinator_calls, op.forwards, op.assignments, op.availability,
                op.availability_clock,
                op.wards, op.landmarks, op.facilities, op.dispatch_hubs, op.stages,
                op.config_versions, op.gazetteer_versions
TO op_console;

GRANT SELECT (id, role, ward, stage, certified_at, certified_until, insured_until, kit_ok,
              research_consent, status, skills, scope_of_practice, cadre_affiliation,
              created_at, updated_at)
ON op.responders TO op_console;

GRANT SELECT (ring, wave) ON op.alerts TO op_console;
