-- name: FunctionExists :one
SELECT EXISTS (SELECT 1 FROM functions WHERE id = ?);

-- name: AssignMember :exec
INSERT INTO user_functions (user_id, function_id, position)
VALUES (?, ?, ?)
ON CONFLICT DO NOTHING;

-- name: ListMembers :many
SELECT id, COALESCE(NULLIF(public_name, ''), name) AS display_name, public_email, email, verified, role
FROM users WHERE deleted_at IS NULL ORDER BY name COLLATE NOCASE, id;

-- name: ListMemberRoles :many
SELECT f.id, f.group_name, f.title, f.email, f.organization_id, o.name AS organization
FROM functions f JOIN organizations o ON o.id = f.organization_id ORDER BY f.position, f.id;

-- name: ListFunctionAssignments :many
SELECT function_id, user_id FROM user_functions ORDER BY position, user_id;

-- name: SaveMemberRecord :execrows
UPDATE users SET name = sqlc.arg(name), public_email = sqlc.arg(email)
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: ListMemberOrganizations :many
SELECT id, name FROM organizations ORDER BY name, id;

-- name: MemberOrganizationExists :one
SELECT EXISTS(SELECT 1 FROM organizations WHERE id = sqlc.arg(id));

-- name: UpsertMemberRole :exec
INSERT INTO functions (id, group_name, title, email, position, organization_id)
VALUES (?, ?, ?, ?, (SELECT COALESCE(MAX(position) + 1, 0) FROM functions), ?)
ON CONFLICT(id) DO UPDATE SET group_name = excluded.group_name, title = excluded.title,
  email = excluded.email, organization_id = excluded.organization_id;

-- name: ListFunctionMemberIDs :many
SELECT CAST(user_id AS TEXT) FROM user_functions WHERE function_id = ? ORDER BY position, user_id;

-- name: ClearFunctionMembers :exec
DELETE FROM user_functions WHERE function_id = ?;

-- name: SetMemberPublicName :execrows
UPDATE users SET public_name = sqlc.arg(name)
WHERE id = CAST(sqlc.arg(id) AS TEXT) AND deleted_at IS NULL
  AND (role IN ('editor', 'admin') OR EXISTS (SELECT 1 FROM user_functions WHERE user_id = users.id));
