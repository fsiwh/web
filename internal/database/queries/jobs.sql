-- name: EnqueueJob :exec
INSERT OR IGNORE INTO jobs (kind, dedupe_key, payload)
VALUES (sqlc.arg(kind), sqlc.arg(dedupe_key), sqlc.arg(payload));

-- name: EnqueueRetiredExamBlobJobs :exec
INSERT OR IGNORE INTO jobs (kind, dedupe_key, payload)
SELECT 'delete_blob', 'blob:' || o.blob_key, json_object('key', o.blob_key)
FROM archive_objects o
WHERE NOT EXISTS (SELECT 1 FROM archive a WHERE a.checksum = o.checksum);

-- name: ListPendingBlobJobs :many
SELECT id, CAST(json_extract(payload, '$.key') AS TEXT) AS blob_key
FROM jobs
WHERE kind = 'delete_blob'
  AND status = 'pending'
  AND run_at <= strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
  AND NOT EXISTS (SELECT 1 FROM archive_objects o WHERE o.blob_key = json_extract(jobs.payload, '$.key'))
  AND NOT EXISTS (SELECT 1 FROM meeting_publications p WHERE p.blob_key = json_extract(jobs.payload, '$.key'))
ORDER BY attempts, run_at, id
LIMIT 16;

-- name: CompleteJob :exec
DELETE FROM jobs WHERE id = sqlc.arg(id);

-- name: FailJob :exec
UPDATE jobs
SET attempts = attempts + 1,
    last_error = sqlc.arg(last_error),
    status = CASE WHEN attempts + 1 >= 10 THEN 'failed' ELSE 'pending' END,
    run_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now', '+' || min(3600, (attempts + 1) * 30) || ' seconds')
WHERE id = sqlc.arg(id);
