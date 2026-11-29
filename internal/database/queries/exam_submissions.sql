-- name: ExamAccountRole :one
SELECT role FROM users WHERE id = sqlc.arg(id) AND active = 1 AND verified = 1 AND deleted_at IS NULL;

-- name: ExamLockSubmission :exec
UPDATE submissions SET id = id WHERE id = sqlc.arg(id);

-- name: ExamSubmissionEntries :many
SELECT id FROM exams WHERE request_id = sqlc.arg(submission_id) AND deleted_at IS NULL ORDER BY id;

-- name: ExamSubmissionHeader :one
SELECT r.id, r.user_id, r.status, r.created_at, r.submitted_at, r.reviewed_at, u.name
FROM submissions AS r
JOIN users AS u ON u.id = r.user_id
WHERE r.id = sqlc.arg(id);

-- name: ExamSubmissionDocuments :many
SELECT a.id, a.module_id, m.name AS title, a.version, a.exam_date, COALESCE(a.comment, '') AS comment, a.nbytes
FROM exams AS a
JOIN modules AS m ON m.id = a.module_id
WHERE a.request_id = sqlc.arg(submission_id) AND a.deleted_at IS NULL
ORDER BY a.id;

-- name: ExamSubmissions :many
SELECT r.id, r.user_id, r.status, r.created_at, r.submitted_at, u.name, CAST(MIN(m.name) AS TEXT) AS title,
       COUNT(DISTINCT a.id) AS document_count, COUNT(DISTINCT m.id) AS module_count
FROM submissions AS r
JOIN users AS u ON u.id = r.user_id
JOIN exams AS a ON a.request_id = r.id AND a.deleted_at IS NULL
JOIN modules AS m ON m.id = a.module_id
WHERE (CAST(sqlc.arg(reviewer) AS INTEGER) AND r.status != 'draft')
   OR (NOT CAST(sqlc.arg(reviewer) AS INTEGER) AND r.user_id = sqlc.arg(user_id))
GROUP BY r.id
ORDER BY CASE r.status WHEN 'pending' THEN 0 ELSE 1 END, r.created_at DESC, r.id DESC;

-- name: ExamOwnedSubmissionStatus :one
SELECT status FROM submissions WHERE id = sqlc.arg(id) AND user_id = sqlc.arg(user_id);

-- name: ExamMarkPending :exec
UPDATE submissions SET status = 'pending', submitted_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = sqlc.arg(id);

-- name: ExamQueueReviewerMail :exec
INSERT OR IGNORE INTO jobs (kind, dedupe_key, payload)
SELECT 'mail',
       'mail:exam_review:' || CAST(sqlc.arg(submission_id) AS TEXT) || ':' || u.id,
       json_object('type', 'exam_review', 'submission_id', CAST(sqlc.arg(submission_id) AS TEXT), 'user_id', u.id)
FROM users AS u
JOIN mail_subs AS p ON p.user_id = u.id
WHERE u.active = 1 AND u.verified = 1 AND u.deleted_at IS NULL AND u.role IN ('admin', 'editor');

-- name: ExamReviewState :one
SELECT status FROM submissions WHERE id = sqlc.arg(id);

-- name: ExamSetEntryLatest :exec
UPDATE exams SET is_latest = sqlc.arg(is_latest) WHERE id = sqlc.arg(id);

-- name: ExamSetDecision :exec
UPDATE submissions SET status = sqlc.arg(status), reviewed_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), reviewed_by = sqlc.arg(user_id) WHERE id = sqlc.arg(id);

-- name: ExamQueueDecisionMail :exec
INSERT INTO jobs (kind, dedupe_key, payload)
VALUES ('mail',
        'mail:exam_decision:' || CAST(sqlc.arg(submission_id) AS TEXT),
        json_object('type', 'exam_decision', 'submission_id', CAST(sqlc.arg(submission_id) AS TEXT), 'status', CAST(sqlc.arg(status) AS TEXT)))
ON CONFLICT(dedupe_key) DO UPDATE SET payload = excluded.payload, status = 'pending', attempts = 0;

-- name: ExamEditTokenRows :many
SELECT r.status, COALESCE(r.reviewed_at, '') AS reviewed_at,
       CAST(COALESCE(r.reviewed_by, '') AS TEXT) AS reviewed_by, a.id, a.group_id, a.edit_version, a.is_latest,
       a.module_id, a.version, a.exam_date, COALESCE(a.comment, '') AS comment, a.checksum, a.nbytes, a.updated_at
FROM submissions AS r
JOIN exams AS a ON a.request_id = r.id AND a.deleted_at IS NULL
WHERE r.id = sqlc.arg(id)
ORDER BY a.id;

-- name: ExamSubmissionStatus :one
SELECT status FROM submissions WHERE id = sqlc.arg(id);

-- name: ExamEditableEntries :many
SELECT id, is_latest FROM exams WHERE request_id = sqlc.arg(submission_id) AND deleted_at IS NULL ORDER BY id;

-- name: ExamReplaceEntryPDF :exec
UPDATE exams SET checksum = sqlc.arg(checksum), nbytes = sqlc.arg(nbytes), mime_type = 'application/pdf' WHERE id = sqlc.arg(id);

-- name: ExamUpdateEntry :exec
UPDATE exams SET module_id = sqlc.arg(module_id), version = sqlc.arg(version), exam_date = sqlc.arg(exam_date),
                 comment = sqlc.narg(comment), updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
WHERE id = sqlc.arg(id);

-- name: ExamInsertSubmission :exec
INSERT INTO submissions (id, user_id) VALUES (sqlc.arg(id), sqlc.arg(user_id));

-- name: ExamSubmissionOwner :one
SELECT user_id, status FROM submissions WHERE id = sqlc.arg(id);

-- name: ExamDeleteDraftDocuments :exec
UPDATE exams SET deleted_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE request_id = sqlc.arg(submission_id) AND deleted_at IS NULL;

-- name: ExamUpdateDraftDocuments :exec
UPDATE exams SET module_id = sqlc.arg(module_id), version = sqlc.arg(version), exam_date = sqlc.arg(exam_date), comment = sqlc.narg(comment)
WHERE request_id = sqlc.arg(submission_id) AND deleted_at IS NULL;

-- name: ExamInsertDraftDocument :exec
INSERT INTO exams (id, group_id, user_id, module_id, version, exam_date, comment, edit_version, is_latest, access_key, mime_type, nbytes, checksum, request_id)
VALUES (sqlc.arg(id), sqlc.arg(group_id), sqlc.arg(user_id), sqlc.arg(module_id), sqlc.arg(version), sqlc.arg(exam_date), sqlc.narg(comment),
        sqlc.arg(edit_version), 0, sqlc.arg(access_key), 'application/pdf', sqlc.arg(nbytes), sqlc.arg(checksum), sqlc.arg(submission_id));
