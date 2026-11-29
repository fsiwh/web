-- name: CountReferencesByNamespace :one
SELECT count(*) FROM public_ids WHERE namespace = ?;

-- name: RetireFixtureReference :exec
UPDATE public_ids SET retired = 1 WHERE namespace = ? AND record_id = ?;
