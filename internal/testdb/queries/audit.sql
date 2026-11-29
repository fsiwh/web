-- name: ListAuditEvents :many
SELECT * FROM audit ORDER BY id;

-- name: CountAuditEventsByUser :one
SELECT count(*) FROM audit WHERE user_id = sqlc.arg(user_id);

-- name: DeleteAuditTestUser :execrows
DELETE FROM users WHERE id = sqlc.arg(id);

-- name: InsertAuditSubmission :exec
INSERT INTO submissions (id, user_id, status)
VALUES (sqlc.arg(id), sqlc.arg(user_id), sqlc.arg(status));

-- name: InsertAuditSubmissionPublicID :exec
INSERT INTO public_ids (namespace, record_id, public_id, retired)
VALUES ('submissions', sqlc.arg(record_id), sqlc.arg(public_id), sqlc.arg(retired));
