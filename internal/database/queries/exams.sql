-- name: GetExam :one
SELECT * FROM exams WHERE id = sqlc.arg(id) AND deleted_at IS NULL LIMIT 1;

-- name: ListExamModules :many
SELECT m.id, m.name, m.program_id, p.name AS program_name,COALESCE(sp.name,p.name) AS study_program,COALESCE(pq.degree,'') AS degree
FROM modules m
JOIN programs p ON p.id = m.program_id AND p.deleted_at IS NULL
LEFT JOIN program_qualifications pq ON pq.legacy_program_id=p.id
LEFT JOIN study_programs sp ON sp.id=pq.study_program_id
WHERE m.deleted_at IS NULL
ORDER BY m.name, m.id;

-- name: GetLatestExamByGroup :one
SELECT * FROM exams WHERE group_id = sqlc.arg(group_id) AND is_latest = 1 AND deleted_at IS NULL LIMIT 1;

-- name: ClearLatestExamByGroup :exec
UPDATE exams SET is_latest = 0 WHERE group_id = sqlc.arg(group_id);
