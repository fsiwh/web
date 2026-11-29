-- name: ExamCheckPlacement :one
SELECT CAST(1 AS INTEGER)
FROM modules AS m
JOIN regulation_modules AS rm ON rm.module_id = m.id
JOIN regulations AS r ON r.id = rm.regulation_id
JOIN programs AS p ON p.id = r.program_id AND p.deleted_at IS NULL
WHERE m.id = sqlc.arg(module_id) AND m.deleted_at IS NULL AND r.year = sqlc.arg(version)
LIMIT 1;

-- name: ExamPreferences :one
SELECT programs, degrees, versions FROM exam_prefs WHERE user_id = sqlc.arg(user_id);

-- name: ExamAccountQualification :one
SELECT p.id, p.name AS program, p.degree
FROM users AS u
JOIN programs AS p ON p.id = u.program_id AND p.deleted_at IS NULL
WHERE u.id = sqlc.arg(user_id);

-- name: ExamSavePreferences :exec
INSERT INTO exam_prefs (user_id, programs, degrees, versions)
VALUES (sqlc.arg(user_id), sqlc.arg(programs), sqlc.arg(degrees), sqlc.arg(versions))
ON CONFLICT(user_id) DO UPDATE SET programs = excluded.programs, degrees = excluded.degrees, versions = excluded.versions;
