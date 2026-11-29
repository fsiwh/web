-- name: GetSettings :one
SELECT data FROM settings WHERE id = 1;

-- name: SaveSettings :execrows
UPDATE settings SET data = sqlc.arg(data) WHERE id = 1;

-- name: HasRole :one
SELECT EXISTS(SELECT 1 FROM roles WHERE id = sqlc.arg(id) AND group_name = sqlc.arg(group_name) AND organization_id = 1);
