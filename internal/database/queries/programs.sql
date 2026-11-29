-- name: GetProgram :one
SELECT * FROM programs WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: ListProgramVersions :many
SELECT pv.* FROM program_versions pv
JOIN programs p ON p.id = pv.program_id AND p.deleted_at IS NULL
ORDER BY pv.name DESC, pv.program_id;

-- name: CreateProgram :one
INSERT INTO programs (id, name) VALUES (sqlc.arg(id), sqlc.arg(name)) RETURNING *;
