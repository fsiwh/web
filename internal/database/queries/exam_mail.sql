-- name: ExamMailPreference :one
SELECT CAST(EXISTS(SELECT 1 FROM mail_subs WHERE user_id=sqlc.arg(user_id)) AS INTEGER);

-- name: ExamSubscribeMail :exec
INSERT INTO mail_subs(user_id) VALUES(sqlc.arg(user_id)) ON CONFLICT DO NOTHING;

-- name: ExamUnsubscribeMail :exec
DELETE FROM mail_subs WHERE user_id=sqlc.arg(user_id);

-- name: ExamClearUserMail :exec
DELETE FROM jobs
WHERE kind = 'mail'
  AND json_extract(payload, '$.type') = 'exam_review'
  AND json_extract(payload, '$.user_id') = CAST(sqlc.arg(user_id) AS INTEGER);

-- name: ExamPruneDecisionMail :exec
DELETE FROM jobs
WHERE kind = 'mail'
  AND json_extract(payload, '$.type') = 'exam_decision'
  AND NOT EXISTS (
    SELECT 1 FROM submissions r JOIN users u ON u.id = r.user_id
    WHERE r.id = json_extract(jobs.payload, '$.submission_id')
      AND r.status = json_extract(jobs.payload, '$.status')
      AND u.active = 1 AND u.verified = 1 AND u.deleted_at IS NULL
  );

-- name: ExamDecisionMailBatch :many
SELECT j.id,
       CAST(json_extract(j.payload, '$.submission_id') AS TEXT) AS submission_id,
       CAST(json_extract(j.payload, '$.status') AS TEXT) AS status,
       u.id AS user_id, u.email, u.name
FROM jobs j
JOIN submissions r ON r.id = json_extract(j.payload, '$.submission_id')
JOIN users u ON u.id = r.user_id
WHERE j.kind = 'mail' AND j.status = 'pending'
  AND json_extract(j.payload, '$.type') = 'exam_decision'
  AND r.status = json_extract(j.payload, '$.status')
  AND u.active = 1 AND u.verified = 1 AND u.deleted_at IS NULL
ORDER BY j.id LIMIT 20;

-- name: ExamAckDecisionMail :exec
DELETE FROM jobs WHERE id = sqlc.arg(id);

-- name: ExamPruneReviewerMail :exec
DELETE FROM jobs
WHERE kind = 'mail'
  AND json_extract(payload, '$.type') = 'exam_review'
  AND NOT EXISTS (
    SELECT 1 FROM users u
    JOIN mail_subs p ON p.user_id = u.id
    JOIN submissions r ON r.id = json_extract(jobs.payload, '$.submission_id')
    WHERE u.id = json_extract(jobs.payload, '$.user_id')
      AND u.active = 1 AND u.verified = 1 AND u.deleted_at IS NULL
      AND u.role IN ('admin', 'editor') AND r.status = 'pending'
  );

-- name: ExamReviewerMailBatch :many
SELECT j.id,
       CAST(json_extract(j.payload, '$.submission_id') AS TEXT) AS submission_id,
       u.id AS user_id, u.email, u.name
FROM jobs j
JOIN users u ON u.id = json_extract(j.payload, '$.user_id')
JOIN mail_subs p ON p.user_id = u.id
JOIN submissions r ON r.id = json_extract(j.payload, '$.submission_id')
WHERE j.kind = 'mail' AND j.status = 'pending'
  AND json_extract(j.payload, '$.type') = 'exam_review'
  AND u.active = 1 AND u.verified = 1 AND u.deleted_at IS NULL
  AND u.role IN ('admin', 'editor') AND r.status = 'pending'
ORDER BY submission_id, u.id LIMIT 20;

-- name: ExamAckReviewerMail :exec
DELETE FROM jobs WHERE id = sqlc.arg(id);
