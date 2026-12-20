-- name: ListReportingIncidents :many
WITH win AS (
    SELECT i.id,
           i.state,
           coalesce(i.severity, '')::text AS severity,
           coalesce(i.category, '')::text AS category,
           coalesce(i.age_band, '')::text AS age_band,
           coalesce(i.ward, '')::text AS ward,
           i.t1, i.t2, i.t3, i.t4, i.t5, i.t6, i.t7,
           i.escalated,
           i.flags,
           (SELECT count(*)::int FROM jsonb_object_keys(i.absorbed)) AS absorbed_count,
           coalesce((SELECT f.facility_id FROM op.forwards f
                      WHERE f.incident_id = i.id AND f.acknowledged_at IS NOT NULL
                      ORDER BY f.acknowledged_at DESC, f.facility_id ASC LIMIT 1), '')::text AS destination_facility,
           coalesce(
               (SELECT c.version FROM op.config_versions c
                 WHERE c.kind = 'gazetteer' AND c.effective_from <= i.t1
                 ORDER BY c.effective_from DESC, c.version DESC LIMIT 1),
               (SELECT c.version FROM op.config_versions c
                 WHERE c.kind = 'gazetteer'
                 ORDER BY c.effective_from ASC, c.version ASC LIMIT 1),
               ''
           )::text AS gaz_version
    FROM op.incidents i
    WHERE i.t1 >= sqlc.arg(from_at)::timestamptz AND i.t1 < sqlc.arg(to_at)::timestamptz
),
arrived AS (
    SELECT e.incident_id,
           count(DISTINCT coalesce(nullif(e.payload ->> 'responder', ''), e.id::text))
               FILTER (WHERE coalesce(nullif(e.payload ->> 'role', ''), a.role) = 'vht')::int AS vht_attended,
           count(DISTINCT coalesce(nullif(e.payload ->> 'responder', ''), e.id::text))
               FILTER (WHERE coalesce(nullif(e.payload ->> 'role', ''), a.role) = 'transporter')::int AS transporter_attended
    FROM op.incident_events e
    JOIN win w ON w.id = e.incident_id
    LEFT JOIN op.assignments a
           ON a.incident_id = e.incident_id
          AND e.payload ? 'responder'
          AND (e.payload ->> 'responder') ~ '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$'
          AND a.responder_id = (e.payload ->> 'responder')::uuid
    WHERE e.type = 'responder.arrived'
    GROUP BY e.incident_id
)
SELECT w.state,
       w.severity,
       w.category,
       w.age_band,
       w.ward,
       coalesce(nullif(wd.dhis2_orgunit_id, ''), w.ward)::text AS ward_org_unit,
       w.t1, w.t2, w.t3, w.t4, w.t5, w.t6, w.t7,
       w.escalated,
       w.flags,
       w.absorbed_count,
       coalesce(ar.vht_attended, 0)::int AS vht_attended,
       coalesce(ar.transporter_attended, 0)::int AS transporter_attended,
       w.destination_facility,
       coalesce(nullif(fac.dhis2_orgunit_id, ''), nullif(fac.mfl_code, ''), w.destination_facility)::text AS facility_org_unit,
       coalesce(fac.mfl_code, '')::text AS facility_mfl_code
FROM win w
LEFT JOIN arrived ar ON ar.incident_id = w.id
LEFT JOIN op.wards wd ON wd.version = w.gaz_version AND wd.id = w.ward
LEFT JOIN op.facilities fac ON fac.version = w.gaz_version AND fac.id = w.destination_facility
ORDER BY w.t1, w.id;

-- name: ListReportingControlEvents :many
SELECT action, recorded_at
FROM op.dispatch_control_log
WHERE recorded_at >= sqlc.arg(from_at)::timestamptz AND recorded_at < sqlc.arg(to_at)::timestamptz
ORDER BY recorded_at, id;
