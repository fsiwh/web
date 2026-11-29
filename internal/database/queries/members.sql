-- name: FunctionExists :one
SELECT EXISTS (SELECT 1 FROM functions WHERE id = ?);

-- name: AssignMember :exec
INSERT INTO user_functions (user_id, function_id, position)
VALUES (?, ?, ?)
ON CONFLICT DO NOTHING;
