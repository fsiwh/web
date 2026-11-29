-- name: SeedOrganizationUsers :exec
INSERT INTO users (id, email, name, password, role, active, verified, deleted_at) VALUES
    (1, 'admin@example.invalid', 'Admin Example', '!', 'admin', 1, 1, NULL),
    (2, 'editor@example.invalid', 'Editor Example', '!', 'editor', 1, 1, NULL),
    (3, 'user@example.invalid', 'User Example', '!', 'user', 1, 1, NULL),
    (4, 'unverified@example.invalid', 'Unverified Editor', '!', 'editor', 1, 0, NULL),
    (5, 'inactive@example.invalid', 'Inactive Editor', '!', 'editor', 0, 1, NULL),
    (6, 'deleted@example.invalid', 'Deleted Admin', '!', 'admin', 1, 1, '2000-01-01T00:00:00Z');

-- name: SeedOtherOrganization :exec
INSERT INTO organizations (id, name) VALUES (2, 'Other Council');

-- name: SeedOrganizationFunctions :exec
INSERT INTO functions (id, group_name, title, position, organization_id) VALUES
    ('chair', 'board', 'Chair', 0, 1),
    ('deputy', 'board', 'Deputy', 1, 1),
    ('publicity', 'departments', 'Publicity', 2, 1),
    ('outside', 'board', 'Other Chair', 3, 2);

-- name: SeedOrganizationDetails :exec
INSERT INTO organization (id, data) VALUES (1, ?);

-- name: OrganizationDetails :one
SELECT data FROM organization WHERE id = 1;

-- name: SetOrganizationUserPublicName :exec
UPDATE users SET public_name = ? WHERE id = ?;

-- name: SetOrganizationFunctionEmail :exec
UPDATE functions SET email = ? WHERE id = ?;

-- name: AssignOrganizationFunction :exec
INSERT INTO user_functions (user_id, function_id) VALUES (?, ?);

-- name: UnassignOrganizationFunction :exec
DELETE FROM user_functions WHERE user_id = ? AND function_id = ?;
