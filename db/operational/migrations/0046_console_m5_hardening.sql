GRANT USAGE ON SCHEMA op TO op_session;

CREATE TABLE op.console_audit_events (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    event_id       uuid        NOT NULL,
    occurred_at    timestamptz NOT NULL DEFAULT clock_timestamp(),
    event_type     text        NOT NULL CHECK (event_type <> ''),
    incident_id    uuid        REFERENCES op.incidents (id),
    staff_id       uuid        NOT NULL,
    payload        jsonb       NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(payload) = 'object'),
    payload_salt   bytea       NOT NULL DEFAULT uuid_send(gen_random_uuid()) CHECK (octet_length(payload_salt) = 16),
    payload_sha256 text        NOT NULL CHECK (payload_sha256 ~ '^[0-9a-f]{64}$')
);

CREATE INDEX console_audit_events_occurred ON op.console_audit_events (occurred_at DESC, id DESC);

CREATE FUNCTION op.console_audit_events_append_only() RETURNS trigger
LANGUAGE plpgsql
SET search_path = op, pg_temp
AS $$
BEGIN
    RAISE EXCEPTION 'op.console_audit_events is append-only' USING ERRCODE = 'SA403';
END
$$;

CREATE TRIGGER console_audit_events_append_only BEFORE UPDATE OR DELETE ON op.console_audit_events
    FOR EACH ROW EXECUTE FUNCTION op.console_audit_events_append_only();
CREATE TRIGGER console_audit_events_no_truncate BEFORE TRUNCATE ON op.console_audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION op.console_audit_events_append_only();

CREATE OR REPLACE FUNCTION op.enqueue_console_audit(
    p_event_id uuid, p_at timestamptz, p_event_type text, p_incident uuid, p_staff uuid, p_payload jsonb
) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_entry   uuid  := uuidv7();
    v_salt    bytea := uuid_send(gen_random_uuid());
    v_payload jsonb := coalesce(p_payload, '{}'::jsonb);
    v_hash    text;
BEGIN
    v_hash := encode(sha256(v_salt || convert_to(v_payload::text, 'UTF8')), 'hex');
    INSERT INTO op.console_audit_events (
        id, event_id, occurred_at, event_type, incident_id, staff_id, payload, payload_salt, payload_sha256
    )
    VALUES (
        v_entry, p_event_id, p_at, p_event_type, p_incident, p_staff, v_payload, v_salt, v_hash
    );
    INSERT INTO op.outbox (id, topic, payload)
    VALUES (v_entry, 'audit', jsonb_build_object(
        'entry_id',       v_entry,
        'event_id',       p_event_id,
        'occurred_at',    p_at,
        'event_type',     p_event_type,
        'incident_id',    p_incident,
        'staff_id',       p_staff,
        'logic_version',  NULL,
        'payload_sha256', v_hash));
END
$$;

CREATE FUNCTION op.set_responder_gates_console(
    p_id uuid, p_certified_at timestamptz, p_insured_until timestamptz,
    p_kit_ok boolean, p_status text, p_staff uuid
) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_at timestamptz := clock_timestamp();
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('responder gate update requires staff identity');
    END IF;
    PERFORM op.set_responder_gates(p_id, p_certified_at, p_insured_until, p_kit_ok, p_status);
    PERFORM op.enqueue_console_audit(
        uuidv7(), v_at, 'responder.gates_updated', NULL, p_staff,
        jsonb_build_object(
            'responder_id', p_id,
            'certified_at', p_certified_at,
            'insured_until', p_insured_until,
            'kit_ok', p_kit_ok,
            'status', p_status
        )
    );
END
$$;

CREATE FUNCTION op.set_responder_qualifications_console(
    p_id uuid, p_certified_until timestamptz, p_skills text[],
    p_scope_of_practice text, p_cadre_affiliation text, p_staff uuid
) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_at timestamptz := clock_timestamp();
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('responder qualification update requires staff identity');
    END IF;
    PERFORM op.set_responder_qualifications(p_id, p_certified_until, p_skills, p_scope_of_practice, p_cadre_affiliation);
    PERFORM op.enqueue_console_audit(
        uuidv7(), v_at, 'responder.qualifications_updated', NULL, p_staff,
        jsonb_build_object(
            'responder_id', p_id,
            'certified_until', p_certified_until,
            'skills', coalesce(p_skills, '{}'),
            'scope_of_practice', coalesce(p_scope_of_practice, ''),
            'cadre_affiliation', coalesce(p_cadre_affiliation, '')
        )
    );
END
$$;

CREATE FUNCTION op.set_responder_availability_console(
    p_id uuid, p_available boolean, p_staff uuid
) RETURNS TABLE (period_from timestamptz, period_until timestamptz)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_at  timestamptz := clock_timestamp();
    v_row record;
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('responder availability update requires staff identity');
    END IF;
    SELECT * INTO v_row FROM op.set_availability(p_id, p_available, 'console');
    PERFORM op.enqueue_console_audit(
        uuidv7(), v_at, 'responder.availability_updated', NULL, p_staff,
        jsonb_build_object(
            'responder_id', p_id,
            'available', p_available,
            'period_from', v_row.period_from,
            'period_until', v_row.period_until
        )
    );
    RETURN QUERY SELECT v_row.period_from, v_row.period_until;
END
$$;

CREATE FUNCTION op.split_incident_checked(
    p_survivor uuid, p_member uuid, p_expected_merge_seq bigint, p_staff uuid
) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_merge_seq bigint;
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('a split needs the coordinator''s staff identity');
    END IF;
    PERFORM 1 FROM op.incidents i WHERE i.id = p_member FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown incident %', p_member USING ERRCODE = 'SA404';
    END IF;
    IF p_expected_merge_seq IS NOT NULL AND p_expected_merge_seq < 0 THEN
        PERFORM op.reject('expected_merge_seq must be >= 0');
    END IF;
    IF p_expected_merge_seq IS NOT NULL AND p_expected_merge_seq > 0 THEN
        SELECT e.seq INTO v_merge_seq
          FROM op.incident_events e
         WHERE e.incident_id = p_member AND e.type = 'incident.merged'
         ORDER BY e.seq DESC
         LIMIT 1;
        IF v_merge_seq IS NULL OR v_merge_seq <> p_expected_merge_seq THEN
            RAISE EXCEPTION 'merge sequence changed (expected %, current %); confirm member merge before retrying',
                p_expected_merge_seq, coalesce(v_merge_seq, 0) USING ERRCODE = 'SA409';
        END IF;
    END IF;
    PERFORM op.split_incident(p_survivor, p_member, p_staff);
END
$$;

ALTER TABLE op.breach_register
    ADD COLUMN pdpo_form7_ref           text NOT NULL DEFAULT ''
        CHECK (pdpo_form7_ref = '' OR pdpo_form7_ref ~ '^[a-zA-Z0-9][a-zA-Z0-9_.:/-]{0,63}$'),
    ADD COLUMN subject_notice_directive text NOT NULL DEFAULT ''
        CHECK (subject_notice_directive IN ('', 'pending_pdpo', 'directed_notify', 'directed_no_notify'));

CREATE FUNCTION op.update_breach_stage_v2(
    p_id uuid, p_status text, p_pdpo_form7_ref text, p_directive text, p_staff uuid
) RETURNS op.breach_register
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_prev      op.breach_register%ROWTYPE;
    v_row       op.breach_register%ROWTYPE;
    v_at        timestamptz := clock_timestamp();
    v_from          int;
    v_to            int;
    v_form7         text := coalesce(trim(p_pdpo_form7_ref), '');
    v_directive     text := coalesce(trim(p_directive), '');
    v_eff_form7     text;
    v_eff_directive text;
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('breach update requires staff identity');
    END IF;
    IF v_form7 <> '' AND v_form7 !~ '^[a-zA-Z0-9][a-zA-Z0-9_.:/-]{0,63}$' THEN
        PERFORM op.reject('invalid pdpo_form7_ref');
    END IF;
    IF v_directive NOT IN ('', 'pending_pdpo', 'directed_notify', 'directed_no_notify') THEN
        PERFORM op.reject('invalid subject_notice_directive');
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
    v_eff_form7 := CASE WHEN v_form7 <> '' THEN v_form7 ELSE v_prev.pdpo_form7_ref END;
    v_eff_directive := CASE WHEN v_directive <> '' THEN v_directive ELSE v_prev.subject_notice_directive END;
    IF v_to >= 2 AND v_eff_form7 = '' THEN
        PERFORM op.reject('pdpo_form7_ref is required before notifying authority or closing');
    END IF;
    IF v_to >= 3 AND (v_from < 2 OR v_prev.notified_authority_at IS NULL) THEN
        PERFORM op.reject('authority must be notified before notifying subjects or closing');
    END IF;
    IF p_status = 'closed' AND v_from = 2 AND v_eff_directive <> 'directed_no_notify' THEN
        PERFORM op.reject('direct closure without subject notice requires directed_no_notify directive');
    END IF;
    IF v_from >= 3 AND v_directive = 'directed_no_notify' THEN
        PERFORM op.reject('cannot set directed_no_notify after subjects were already notified');
    END IF;
    UPDATE op.breach_register
       SET status                   = p_status,
           contained_at             = CASE WHEN p_status = 'contained' THEN coalesce(contained_at, v_at) ELSE contained_at END,
           notified_authority_at    = CASE WHEN p_status = 'notified_authority' THEN coalesce(notified_authority_at, v_at) ELSE notified_authority_at END,
           notified_subjects_at     = CASE WHEN p_status = 'notified_subjects' THEN coalesce(notified_subjects_at, v_at) ELSE notified_subjects_at END,
           closed_at                = CASE WHEN p_status = 'closed' THEN coalesce(closed_at, v_at) ELSE closed_at END,
           pdpo_form7_ref           = v_eff_form7,
           subject_notice_directive = v_eff_directive,
           owner_staff_id           = p_staff,
           updated_at               = v_at
     WHERE id = p_id
     RETURNING * INTO v_row;
    PERFORM op.enqueue_console_audit(
        uuidv7(), v_at, 'breach.updated', NULL, p_staff,
        jsonb_build_object(
            'breach_id', p_id,
            'status', p_status,
            'pdpo_form7_ref', v_row.pdpo_form7_ref,
            'subject_notice_directive', v_row.subject_notice_directive
        )
    );
    RETURN v_row;
END
$$;

CREATE FUNCTION op.reconcile_breach_authority_notice(
    p_id uuid, p_pdpo_form7_ref text, p_notified_at timestamptz, p_staff uuid
) RETURNS op.breach_register
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_prev  op.breach_register%ROWTYPE;
    v_row   op.breach_register%ROWTYPE;
    v_at    timestamptz := clock_timestamp();
    v_form7 text := coalesce(trim(p_pdpo_form7_ref), '');
BEGIN
    IF p_staff IS NULL THEN
        PERFORM op.reject('breach reconciliation requires staff identity');
    END IF;
    IF v_form7 = '' OR v_form7 !~ '^[a-zA-Z0-9][a-zA-Z0-9_.:/-]{0,63}$' THEN
        PERFORM op.reject('reconciliation requires valid pdpo_form7_ref');
    END IF;
    IF p_notified_at IS NULL OR p_notified_at > v_at THEN
        PERFORM op.reject('reconciliation requires actual past notified_authority_at timestamp');
    END IF;
    SELECT * INTO v_prev FROM op.breach_register b WHERE b.id = p_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'unknown breach %', p_id USING ERRCODE = 'SA404';
    END IF;
    IF v_prev.status <> 'notified_subjects' OR v_prev.notified_authority_at IS NOT NULL THEN
        PERFORM op.reject('reconciliation applies only to notified_subjects breaches missing notified_authority_at');
    END IF;
    IF p_notified_at < v_prev.detected_at THEN
        PERFORM op.reject('notified_authority_at cannot precede detected_at');
    END IF;
    UPDATE op.breach_register
       SET notified_authority_at = p_notified_at,
           pdpo_form7_ref        = v_form7,
           owner_staff_id        = p_staff,
           updated_at            = v_at
     WHERE id = p_id
     RETURNING * INTO v_row;
    PERFORM op.enqueue_console_audit(
        uuidv7(), v_at, 'breach.authority_reconciled', NULL, p_staff,
        jsonb_build_object(
            'breach_id', p_id,
            'pdpo_form7_ref', v_row.pdpo_form7_ref,
            'notified_authority_at', v_row.notified_authority_at
        )
    );
    RETURN v_row;
END
$$;

DELETE FROM op.console_sessions;

ALTER TABLE op.console_sessions
    ADD COLUMN subject         text        NOT NULL DEFAULT '' CHECK (char_length(subject) <= 255),
    ADD COLUMN sid             text        NOT NULL DEFAULT '' CHECK (char_length(sid) <= 255),
    ADD COLUMN auth_time       timestamptz,
    ADD COLUMN acr             text        NOT NULL DEFAULT '' CHECK (char_length(acr) <= 128),
    ADD COLUMN amr             text[]      NOT NULL DEFAULT '{}',
    ADD COLUMN idle_expires_at timestamptz NOT NULL DEFAULT (clock_timestamp() + interval '30 minutes');

CREATE INDEX console_sessions_sid ON op.console_sessions (sid) WHERE sid <> '';
CREATE INDEX console_sessions_subject ON op.console_sessions (subject) WHERE subject <> '';
CREATE INDEX console_sessions_idle_expires ON op.console_sessions (idle_expires_at);

CREATE TABLE op.console_logout_jtis (
    issuer     text        NOT NULL CHECK (issuer <> '' AND char_length(issuer) <= 512),
    jti        text        NOT NULL CHECK (jti <> '' AND char_length(jti) <= 255),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (issuer, jti)
);

CREATE INDEX console_logout_jtis_expires ON op.console_logout_jtis (expires_at);

CREATE FUNCTION op.apply_console_backchannel_logout(
    p_issuer text, p_jti text, p_sid text, p_subject text, p_expires_at timestamptz
) RETURNS TABLE (recorded boolean, revoked_count int)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_now     timestamptz := clock_timestamp();
    v_issuer  text := coalesce(trim(p_issuer), '');
    v_jti     text := coalesce(trim(p_jti), '');
    v_sid     text := coalesce(trim(p_sid), '');
    v_subject text := coalesce(trim(p_subject), '');
    v_count   int := 0;
BEGIN
    IF v_issuer = '' OR v_jti = '' OR p_expires_at IS NULL THEN
        PERFORM op.reject('backchannel logout requires issuer, jti, and expires_at');
    END IF;
    IF v_sid = '' AND v_subject = '' THEN
        PERFORM op.reject('backchannel logout requires sid or subject');
    END IF;
    DELETE FROM op.console_logout_jtis WHERE expires_at <= v_now;
    INSERT INTO op.console_logout_jtis (issuer, jti, expires_at)
    VALUES (v_issuer, v_jti, p_expires_at)
    ON CONFLICT (issuer, jti) DO NOTHING;
    IF NOT FOUND THEN
        RETURN QUERY SELECT false, 0;
        RETURN;
    END IF;
    IF v_sid <> '' THEN
        DELETE FROM op.console_sessions WHERE sid = v_sid;
    ELSE
        DELETE FROM op.console_sessions WHERE subject = v_subject;
    END IF;
    GET DIAGNOSTICS v_count = ROW_COUNT;
    RETURN QUERY SELECT true, v_count;
END
$$;

CREATE TABLE op.console_pending_auth (
    state_hash   bytea       PRIMARY KEY CHECK (octet_length(state_hash) = 32),
    nonce        text        NOT NULL CHECK (nonce <> '' AND char_length(nonce) <= 128),
    verifier     text        NOT NULL CHECK (verifier <> '' AND char_length(verifier) <= 128),
    binding_hash bytea       NOT NULL CHECK (octet_length(binding_hash) = 32),
    expires_at   timestamptz NOT NULL
);

CREATE INDEX console_pending_auth_expires ON op.console_pending_auth (expires_at);

CREATE FUNCTION op.upsert_console_session_v2(
    p_id_hash bytea, p_staff_id uuid, p_role text, p_display_name text,
    p_subject text, p_sid text, p_dpop_jkt text,
    p_auth_time timestamptz, p_acr text, p_amr text[],
    p_expires_at timestamptz, p_idle_expires_at timestamptz
) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_existing uuid;
    v_now      timestamptz := clock_timestamp();
    v_idle     timestamptz := least(p_expires_at, coalesce(p_idle_expires_at, p_expires_at));
BEGIN
    DELETE FROM op.console_sessions WHERE expires_at <= v_now OR idle_expires_at <= v_now;
    SELECT staff_id INTO v_existing FROM op.console_sessions WHERE id_hash = p_id_hash FOR UPDATE;
    IF FOUND THEN
        IF v_existing <> p_staff_id THEN
            RAISE EXCEPTION 'console session hash belongs to another staff member' USING ERRCODE = 'SA409';
        END IF;
        UPDATE op.console_sessions
           SET last_seen_at    = v_now,
               expires_at      = p_expires_at,
               idle_expires_at = v_idle,
               auth_time       = coalesce(p_auth_time, auth_time),
               acr             = coalesce(p_acr, acr),
               amr             = coalesce(p_amr, amr),
               sid             = coalesce(p_sid, sid),
               subject         = coalesce(p_subject, subject)
         WHERE id_hash = p_id_hash;
        RETURN;
    END IF;
    INSERT INTO op.console_sessions (
        id_hash, staff_id, role, display_name, subject, sid, dpop_jkt,
        auth_time, acr, amr, created_at, last_seen_at, expires_at, idle_expires_at
    )
    VALUES (
        p_id_hash, p_staff_id, p_role, p_display_name, coalesce(p_subject, ''), coalesce(p_sid, ''),
        coalesce(p_dpop_jkt, ''), p_auth_time, coalesce(p_acr, ''), coalesce(p_amr, '{}'),
        v_now, v_now, p_expires_at, v_idle
    );
END
$$;

CREATE FUNCTION op.lookup_console_session_v2(
    p_id_hash bytea, p_touch boolean, p_idle_seconds int
) RETURNS TABLE (
    staff_id uuid, role text, display_name text, subject text, sid text,
    dpop_jkt text, auth_time timestamptz, acr text, amr text[],
    expires_at timestamptz, idle_expires_at timestamptz
)
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_now      timestamptz := clock_timestamp();
    v_row      op.console_sessions%ROWTYPE;
    v_new_idle timestamptz;
BEGIN
    SELECT * INTO v_row
      FROM op.console_sessions s
     WHERE s.id_hash = p_id_hash
       AND s.expires_at > v_now
       AND s.idle_expires_at > v_now;
    IF NOT FOUND THEN
        RETURN;
    END IF;
    IF p_touch AND p_idle_seconds > 0 THEN
        v_new_idle := least(v_row.expires_at, v_now + make_interval(secs => p_idle_seconds));
        UPDATE op.console_sessions AS s
           SET last_seen_at    = v_now,
               idle_expires_at = v_new_idle
         WHERE s.id_hash = p_id_hash
           AND s.expires_at > v_now
           AND s.idle_expires_at > v_now;
        IF NOT FOUND THEN
            RETURN;
        END IF;
        v_row.idle_expires_at := v_new_idle;
    END IF;
    RETURN QUERY SELECT
        v_row.staff_id, v_row.role, v_row.display_name, v_row.subject, v_row.sid,
        v_row.dpop_jkt, v_row.auth_time, v_row.acr, v_row.amr,
        v_row.expires_at, v_row.idle_expires_at;
END
$$;

CREATE FUNCTION op.revoke_console_sessions_by_sid(p_sid text) RETURNS int
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_count int := 0;
BEGIN
    IF p_sid IS NULL OR p_sid = '' THEN
        RETURN 0;
    END IF;
    DELETE FROM op.console_sessions WHERE sid = p_sid;
    GET DIAGNOSTICS v_count = ROW_COUNT;
    RETURN v_count;
END
$$;

CREATE FUNCTION op.revoke_console_sessions_by_subject(p_subject text) RETURNS int
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_count int := 0;
BEGIN
    IF p_subject IS NULL OR p_subject = '' THEN
        RETURN 0;
    END IF;
    DELETE FROM op.console_sessions WHERE subject = p_subject;
    GET DIAGNOSTICS v_count = ROW_COUNT;
    RETURN v_count;
END
$$;

CREATE FUNCTION op.put_console_pending_auth(
    p_state_hash bytea, p_nonce text, p_verifier text,
    p_binding_hash bytea, p_expires_at timestamptz, p_max_rows int
) RETURNS void
LANGUAGE plpgsql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
DECLARE
    v_now   timestamptz := clock_timestamp();
    v_count int;
BEGIN
    PERFORM pg_advisory_xact_lock(hashtext('op.console_pending_auth'));
    DELETE FROM op.console_pending_auth WHERE expires_at <= v_now;
    SELECT count(*)::int INTO v_count FROM op.console_pending_auth;
    IF p_max_rows > 0 AND v_count >= p_max_rows THEN
        RAISE EXCEPTION 'too many pending logins' USING ERRCODE = 'SA429';
    END IF;
    INSERT INTO op.console_pending_auth (state_hash, nonce, verifier, binding_hash, expires_at)
    VALUES (p_state_hash, p_nonce, p_verifier, p_binding_hash, p_expires_at);
END
$$;

CREATE FUNCTION op.consume_console_pending_auth(p_state_hash bytea)
RETURNS TABLE (nonce text, verifier text, binding_hash bytea, expires_at timestamptz)
LANGUAGE sql VOLATILE SECURITY DEFINER
SET search_path = op, pg_temp
AS $$
    DELETE FROM op.console_pending_auth
     WHERE state_hash = p_state_hash AND expires_at > clock_timestamp()
    RETURNING nonce, verifier, binding_hash, expires_at;
$$;

CREATE INDEX reveal_log_revealed_at ON op.reveal_log (revealed_at DESC, id DESC);
CREATE INDEX follow_ups_open_updated ON op.follow_ups (updated_at DESC, incident_id ASC)
    WHERE status IN ('queued', 'awaiting_consent');

REVOKE ALL ON FUNCTION
    op.console_audit_events_append_only(),
    op.set_responder_gates_console(uuid, timestamptz, timestamptz, boolean, text, uuid),
    op.set_responder_qualifications_console(uuid, timestamptz, text[], text, text, uuid),
    op.set_responder_availability_console(uuid, boolean, uuid),
    op.split_incident_checked(uuid, uuid, bigint, uuid),
    op.update_breach_stage_v2(uuid, text, text, text, uuid),
    op.reconcile_breach_authority_notice(uuid, text, timestamptz, uuid),
    op.upsert_console_session_v2(bytea, uuid, text, text, text, text, text, timestamptz, text, text[], timestamptz, timestamptz),
    op.lookup_console_session_v2(bytea, boolean, int),
    op.revoke_console_sessions_by_sid(text),
    op.revoke_console_sessions_by_subject(text),
    op.put_console_pending_auth(bytea, text, text, bytea, timestamptz, int),
    op.consume_console_pending_auth(bytea),
    op.apply_console_backchannel_logout(text, text, text, text, timestamptz)
FROM PUBLIC;

REVOKE EXECUTE ON FUNCTION
    op.upsert_console_session(bytea, uuid, text, text, text, timestamptz),
    op.lookup_console_session(bytea),
    op.delete_console_session(bytea),
    op.update_breach_stage(uuid, text, uuid)
FROM op_console;

GRANT SELECT ON op.console_audit_events TO op_console;

GRANT EXECUTE ON FUNCTION
    op.set_responder_gates_console(uuid, timestamptz, timestamptz, boolean, text, uuid),
    op.set_responder_qualifications_console(uuid, timestamptz, text[], text, text, uuid),
    op.set_responder_availability_console(uuid, boolean, uuid),
    op.split_incident_checked(uuid, uuid, bigint, uuid),
    op.update_breach_stage_v2(uuid, text, text, text, uuid),
    op.reconcile_breach_authority_notice(uuid, text, timestamptz, uuid)
TO op_console;

GRANT EXECUTE ON FUNCTION
    op.upsert_console_session_v2(bytea, uuid, text, text, text, text, text, timestamptz, text, text[], timestamptz, timestamptz),
    op.lookup_console_session_v2(bytea, boolean, int),
    op.delete_console_session(bytea),
    op.revoke_console_sessions_by_sid(text),
    op.revoke_console_sessions_by_subject(text),
    op.put_console_pending_auth(bytea, text, text, bytea, timestamptz, int),
    op.consume_console_pending_auth(bytea),
    op.apply_console_backchannel_logout(text, text, text, text, timestamptz)
TO op_session;
