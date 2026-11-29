-- name: InsertWebSession :exec
INSERT INTO web_sessions (id, user_id, expires_at) VALUES (?, ?, ?);

-- name: WebSessionOwner :one
SELECT user_id FROM web_sessions WHERE id = ?;

-- name: SetUserEmail :exec
UPDATE users SET email = sqlc.arg(email) WHERE id = sqlc.arg(id);

-- name: AddPublicID :exec
INSERT INTO public_ids (namespace, record_id, public_id, retired) VALUES (?, ?, ?, ?);

-- name: DeletePublicID :exec
DELETE FROM public_ids WHERE namespace = ? AND record_id = ?;

-- name: SetPublicIDRetired :exec
UPDATE public_ids SET retired = sqlc.arg(retired) WHERE namespace = ? AND record_id = ?;

-- name: SetPublicID :exec
UPDATE public_ids SET public_id = sqlc.arg(public_id) WHERE namespace = ? AND record_id = ?;

-- name: ReplacePublicID :exec
INSERT OR REPLACE INTO public_ids (namespace, record_id, public_id) VALUES (?, ?, ?);

-- name: GetPublicID :one
SELECT public_id, retired FROM public_ids WHERE namespace = ? AND record_id = ?;
