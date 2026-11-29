-- name: LoadOrganizationSettings :one
SELECT data FROM organization WHERE id = 1;

-- name: SaveOrganizationSettings :execrows
UPDATE organization SET data = sqlc.arg(data) WHERE id = 1;

-- name: HasOrganizationFunction :one
SELECT EXISTS(SELECT 1 FROM functions WHERE id = sqlc.arg(id) AND group_name = sqlc.arg(group_name) AND organization_id = 1);
