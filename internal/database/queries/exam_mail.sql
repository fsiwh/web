-- name: ExamMailPreference :one
SELECT CAST(EXISTS(SELECT 1 FROM submission_mail_subscriptions WHERE user_id=sqlc.arg(user_id)) AS INTEGER);

-- name: ExamSubscribeMail :exec
INSERT INTO submission_mail_subscriptions(user_id) VALUES(sqlc.arg(user_id)) ON CONFLICT DO NOTHING;

-- name: ExamUnsubscribeMail :exec
DELETE FROM submission_mail_subscriptions WHERE user_id=sqlc.arg(user_id);

-- name: ExamClearUserMail :exec
DELETE FROM submission_mail_outbox WHERE user_id=sqlc.arg(user_id);

-- name: ExamPruneDecisionMail :exec
DELETE FROM submission_decision_mail_outbox AS o WHERE NOT EXISTS (
 SELECT 1 FROM archive_requests r JOIN users u ON u.id=r.user_id
 WHERE r.id=o.submission_id AND r.status=o.status AND u.active=1 AND u.verified=1 AND u.deleted_at IS NULL);

-- name: ExamDecisionMailBatch :many
SELECT o.id,o.submission_id,o.status,u.id AS user_id,u.email,u.name
FROM submission_decision_mail_outbox o JOIN archive_requests r ON r.id=o.submission_id JOIN users u ON u.id=r.user_id
WHERE r.status=o.status AND u.active=1 AND u.verified=1 AND u.deleted_at IS NULL ORDER BY o.id LIMIT 20;

-- name: ExamAckDecisionMail :exec
DELETE FROM submission_decision_mail_outbox WHERE id=sqlc.arg(id);

-- name: ExamPruneReviewerMail :exec
DELETE FROM submission_mail_outbox AS o WHERE NOT EXISTS (
 SELECT 1 FROM users u JOIN submission_mail_subscriptions p ON p.user_id=u.id JOIN archive_requests r ON r.id=o.submission_id
 WHERE u.id=o.user_id AND u.active=1 AND u.verified=1 AND u.deleted_at IS NULL AND u.role IN ('admin','editor') AND r.status='pending');

-- name: ExamReviewerMailBatch :many
SELECT o.submission_id,o.user_id,u.email,u.name
FROM submission_mail_outbox o JOIN users u ON u.id=o.user_id
JOIN submission_mail_subscriptions p ON p.user_id=u.id JOIN archive_requests r ON r.id=o.submission_id
WHERE u.active=1 AND u.verified=1 AND u.deleted_at IS NULL AND u.role IN ('admin','editor') AND r.status='pending'
ORDER BY o.submission_id,o.user_id LIMIT 20;

-- name: ExamAckReviewerMail :exec
DELETE FROM submission_mail_outbox WHERE submission_id=sqlc.arg(submission_id) AND user_id=sqlc.arg(user_id);
