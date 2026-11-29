-- name: GetExam :one
SELECT * FROM exams WHERE id = sqlc.arg(id) AND deleted_at IS NULL LIMIT 1;
