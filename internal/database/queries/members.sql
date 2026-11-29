-- name: RoleExists :one
SELECT EXISTS (SELECT 1 FROM roles WHERE id = ?);

-- name: AssignMember :exec
INSERT INTO members (user_id, function_id, position)
VALUES (?, ?, ?)
ON CONFLICT DO NOTHING;

-- name: ListMembers :many
SELECT id, COALESCE(NULLIF(public_name, ''), name) AS display_name, public_email, email, verified, role
FROM users WHERE deleted_at IS NULL ORDER BY name COLLATE NOCASE, id;

-- name: ListMemberRoles :many
SELECT f.id, f.group_name, f.title, f.email, f.organization_id, o.name AS organization
FROM roles f JOIN orgs o ON o.id = f.organization_id ORDER BY f.position, f.id;

-- name: ListRoleMembers :many
SELECT function_id, user_id FROM members ORDER BY position, user_id;

-- name: SaveMemberRecord :execrows
UPDATE users SET name = sqlc.arg(name), public_email = sqlc.arg(email)
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: ListOrgs :many
SELECT id, name FROM orgs ORDER BY name, id;

-- name: OrgExists :one
SELECT EXISTS(SELECT 1 FROM orgs WHERE id = sqlc.arg(id));

-- name: UpsertRole :exec
INSERT INTO roles (id, group_name, title, email, position, organization_id)
VALUES (?, ?, ?, ?, (SELECT COALESCE(MAX(position) + 1, 0) FROM roles), ?)
ON CONFLICT(id) DO UPDATE SET group_name = excluded.group_name, title = excluded.title,
  email = excluded.email, organization_id = excluded.organization_id;

-- name: ListRoleMemberIDs :many
SELECT CAST(user_id AS TEXT) FROM members WHERE function_id = ? ORDER BY position, user_id;

-- name: ClearRoleMembers :exec
DELETE FROM members WHERE function_id = ?;

-- name: SetMemberPublicName :execrows
UPDATE users SET public_name = sqlc.arg(name)
WHERE id = CAST(sqlc.arg(id) AS TEXT) AND deleted_at IS NULL
  AND (role IN ('editor', 'admin') OR EXISTS (SELECT 1 FROM members WHERE user_id = users.id));
