-- name: CreateUser :one
INSERT INTO users (
  id, email, name, password, role, active, verified, program_id, verification_token, avatar_url
) VALUES (
  sqlc.arg(id), sqlc.arg(email), sqlc.arg(name), sqlc.arg(password),
  COALESCE(sqlc.arg(role), 'user'),
  COALESCE(sqlc.arg(active), 0),
  0,
  sqlc.arg(program_id),
  sqlc.arg(verification_token),
  sqlc.arg(avatar_url)
)
RETURNING *;

-- name: GetEditorialRole :one
SELECT role FROM users WHERE id = sqlc.arg(user_id) AND active = 1 AND verified = 1 AND deleted_at IS NULL
  AND role IN ('admin', 'editor');

-- name: GetUser :one
SELECT *
FROM users
WHERE id = sqlc.arg(id) AND deleted_at IS NULL
LIMIT 1;

-- name: GetUserByEmail :one
SELECT *
FROM users
WHERE lower(email) = lower(sqlc.arg(email)) AND deleted_at IS NULL
LIMIT 1;

-- name: SetUserActive :one
UPDATE users
SET active = sqlc.arg(active)
WHERE id = sqlc.arg(id) AND deleted_at IS NULL
RETURNING *;

-- name: SetUserRole :one
UPDATE users
SET role = sqlc.arg(role)
WHERE id = sqlc.arg(id) AND deleted_at IS NULL
RETURNING *;

-- name: VerifyUser :one
UPDATE users
SET verified = 1,
    verified_at = strftime('%Y-%m-%dT%H:%M:%SZ','now'),
    verification_token = NULL
WHERE id = sqlc.arg(id) AND deleted_at IS NULL
RETURNING *;

-- name: UpdateUserPassword :one
UPDATE users
SET password = sqlc.arg(password),
    password_reset_token = NULL,
    password_reset_expires = NULL
WHERE id = sqlc.arg(id) AND deleted_at IS NULL
RETURNING *;
