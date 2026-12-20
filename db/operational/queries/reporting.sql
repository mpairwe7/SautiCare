-- name: ListReportingIncidents :many
SELECT i.state,
       coalesce(i.severity, '')::text AS severity,
       coalesce(i.category, '')::text AS category,
       coalesce(i.age_band, '')::text AS age_band,
       coalesce(i.ward, '')::text AS ward,
       i.t1, i.t2, i.t3, i.t4, i.t5, i.t6, i.t7,
       i.escalated,
       i.flags,
       (SELECT count(*)::int FROM jsonb_object_keys(i.absorbed)) AS absorbed_count,
       (SELECT count(*)::int FROM op.assignments a WHERE a.incident_id = i.id) AS responders_attended,
       coalesce((SELECT f.facility_id FROM op.forwards f
                  WHERE f.incident_id = i.id AND f.acknowledged_at IS NOT NULL
                  ORDER BY f.acknowledged_at DESC, f.facility_id ASC LIMIT 1), '')::text AS destination_facility
FROM op.incidents i
WHERE i.t1 >= sqlc.arg(from_at)::timestamptz AND i.t1 < sqlc.arg(to_at)::timestamptz
ORDER BY i.t1, i.id;

-- name: ListReportingControlEvents :many
SELECT action, recorded_at
FROM op.dispatch_control_log
WHERE recorded_at >= sqlc.arg(from_at)::timestamptz AND recorded_at < sqlc.arg(to_at)::timestamptz
ORDER BY recorded_at, id;
