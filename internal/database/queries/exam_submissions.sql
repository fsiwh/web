-- name: ExamAccountRole :one
SELECT role FROM users WHERE id=sqlc.arg(id) AND active=1 AND verified=1 AND deleted_at IS NULL;

-- name: ExamLockSubmission :exec
UPDATE submissions SET id=id WHERE id=sqlc.arg(id);

-- name: ExamSubmissionEntries :many
SELECT id FROM exams WHERE request_id=sqlc.arg(submission_id) AND deleted_at IS NULL ORDER BY id;

-- name: ExamSubmissionHeader :one
SELECT r.id,r.user_id,r.status,r.revision_of,r.created_at,r.submitted_at,r.reviewed_at,u.name
FROM submissions r JOIN users u ON u.id=r.user_id WHERE r.id=sqlc.arg(id);

-- name: ExamSubmissionDocuments :many
SELECT a.id,a.module_id,m.name AS title,p.name AS program,a.version,a.exam_date,COALESCE(a.comment,'') AS comment,a.nbytes
FROM exams a JOIN modules m ON m.id=a.module_id JOIN programs p ON p.id=m.program_id
WHERE a.request_id=sqlc.arg(submission_id) AND a.deleted_at IS NULL ORDER BY a.id;

-- name: ExamSubmissions :many
SELECT r.id,r.user_id,r.status,r.created_at,r.submitted_at,u.name,CAST(MIN(m.name) AS TEXT) AS title,
 COUNT(DISTINCT a.id) AS document_count,COUNT(DISTINCT m.name) AS module_count
FROM submissions r JOIN users u ON u.id=r.user_id JOIN exams a ON a.request_id=r.id AND a.deleted_at IS NULL
JOIN archive_placements b ON b.archive_id=a.id JOIN modules m ON m.id=b.module_id
WHERE (CAST(sqlc.arg(reviewer) AS INTEGER) AND r.status!='draft') OR (NOT CAST(sqlc.arg(reviewer) AS INTEGER) AND r.user_id=sqlc.arg(user_id))
GROUP BY r.id ORDER BY CASE r.status WHEN 'pending' THEN 0 ELSE 1 END,r.created_at DESC,r.id DESC;

-- name: ExamOwnedSubmissionStatus :one
SELECT status FROM submissions WHERE id=sqlc.arg(id) AND user_id=sqlc.arg(user_id);

-- name: ExamMarkPending :exec
UPDATE submissions SET status='pending',submitted_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id=sqlc.arg(id);

-- name: ExamQueueReviewerMail :exec
INSERT OR IGNORE INTO jobs (kind, dedupe_key, payload)
SELECT 'mail',
       'mail:exam_review:' || CAST(sqlc.arg(submission_id) AS TEXT) || ':' || u.id,
       json_object('type', 'exam_review', 'submission_id', CAST(sqlc.arg(submission_id) AS TEXT), 'user_id', u.id)
FROM users u JOIN mail_subs p ON p.user_id = u.id
WHERE u.active = 1 AND u.verified = 1 AND u.deleted_at IS NULL AND u.role IN ('admin', 'editor');

-- name: ExamReviewState :one
SELECT status,revision_of FROM submissions WHERE id=sqlc.arg(id);

-- name: ExamHasNewerHead :one
SELECT CAST(EXISTS(SELECT 1 FROM exams WHERE group_id=sqlc.arg(group_id) AND is_latest=1 AND deleted_at IS NULL AND edit_version>sqlc.arg(edit_version)) AS INTEGER);

-- name: ExamMatchingDocument :one
SELECT a.id,a.group_id,CAST((SELECT MAX(edit_version)+1 FROM exams h WHERE h.group_id=a.group_id) AS INTEGER) AS next_version
FROM exams a LEFT JOIN submissions r ON r.id=a.request_id
WHERE a.id!=sqlc.arg(id) AND a.checksum=sqlc.arg(checksum) AND a.nbytes=sqlc.arg(nbytes)
AND (SELECT original.user_id FROM exams original WHERE original.group_id=a.group_id ORDER BY original.edit_version,original.id LIMIT 1)=CAST(sqlc.arg(owner_id) AS INTEGER)
AND a.exam_date=sqlc.arg(exam_date) AND COALESCE(a.comment,'')=COALESCE(CAST(sqlc.narg(comment) AS TEXT),'')
AND a.is_latest=1 AND a.deleted_at IS NULL AND (r.id IS NULL OR r.status='approved')
AND NOT EXISTS(SELECT 1 FROM exam_aliases x WHERE x.legacy_id=a.id AND x.canonical_id!=a.id) ORDER BY a.id LIMIT 1;

-- name: ExamCopyAssignments :exec
INSERT OR IGNORE INTO exam_modules(archive_id,module_id,version)
SELECT CAST(sqlc.arg(entry_id) AS INTEGER),p.module_id,p.version FROM archive_placements p WHERE p.archive_id=sqlc.arg(source_id);

-- name: ExamAliasGroup :exec
INSERT OR REPLACE INTO exam_group_aliases(group_id,canonical_group_id) VALUES(sqlc.arg(group_id),sqlc.arg(canonical_group_id));

-- name: ExamMoveEntryToGroup :exec
UPDATE exams SET group_id=sqlc.arg(group_id),edit_version=sqlc.arg(edit_version) WHERE id=sqlc.arg(id);

-- name: ExamClearAliasHeads :exec
UPDATE exams SET is_latest=0 WHERE group_id IN (SELECT group_id FROM exam_group_aliases WHERE canonical_group_id=sqlc.arg(group_id));

-- name: ExamSetEntryLatest :exec
UPDATE exams SET is_latest=sqlc.arg(is_latest) WHERE id=sqlc.arg(id);

-- name: ExamRestorePriorHead :exec
UPDATE exams SET is_latest=1 WHERE id=(
 SELECT a.id FROM exams a LEFT JOIN submissions r ON r.id=a.request_id
 WHERE a.group_id=sqlc.arg(group_id) AND a.deleted_at IS NULL AND a.edit_version<sqlc.arg(edit_version)
 AND (r.id IS NULL OR r.status='approved') AND (a.request_id IS NULL OR a.request_id!=CAST(sqlc.arg(submission_id) AS TEXT))
 AND NOT EXISTS(SELECT 1 FROM exam_aliases x WHERE x.legacy_id=a.id AND x.canonical_id!=a.id)
 ORDER BY a.edit_version DESC,a.id DESC LIMIT 1);

-- name: ExamSetDecision :exec
UPDATE submissions SET status=sqlc.arg(status),reviewed_at=strftime('%Y-%m-%dT%H:%M:%SZ','now'),reviewed_by=sqlc.arg(user_id) WHERE id=sqlc.arg(id);

-- name: ExamQueueDecisionMail :exec
INSERT INTO jobs (kind, dedupe_key, payload)
VALUES ('mail',
        'mail:exam_decision:' || CAST(sqlc.arg(submission_id) AS TEXT),
        json_object('type', 'exam_decision', 'submission_id', CAST(sqlc.arg(submission_id) AS TEXT), 'status', CAST(sqlc.arg(status) AS TEXT)))
ON CONFLICT(dedupe_key) DO UPDATE SET payload = excluded.payload, status = 'pending', attempts = 0;

-- name: ExamEditTokenRows :many
SELECT r.status,CAST(COALESCE(r.revision_of,'') AS TEXT) AS revision_of,COALESCE(r.reviewed_at,'') AS reviewed_at,
 CAST(COALESCE(r.reviewed_by,'') AS TEXT) AS reviewed_by,a.id,a.group_id,a.edit_version,a.is_latest,a.module_id,a.version,
 a.exam_date,COALESCE(a.comment,'') AS comment,a.checksum,a.nbytes,a.updated_at,p.module_id AS placement_module_id,p.version AS placement_version
FROM submissions r JOIN exams a ON a.request_id=r.id AND a.deleted_at IS NULL JOIN archive_placements p ON p.archive_id=a.id
WHERE r.id=sqlc.arg(id) ORDER BY a.id,p.module_id,p.version;

-- name: ExamSubmissionStatus :one
SELECT status FROM submissions WHERE id=sqlc.arg(id);

-- name: ExamEditableEntries :many
SELECT id,is_latest FROM exams WHERE request_id=sqlc.arg(submission_id) AND deleted_at IS NULL ORDER BY id;

-- name: ExamReplaceEntryPDF :exec
UPDATE exams SET checksum=sqlc.arg(checksum),nbytes=sqlc.arg(nbytes),mime_type='application/pdf' WHERE id=sqlc.arg(id);

-- name: ExamUpdateEntry :exec
UPDATE exams SET module_id=sqlc.arg(module_id),version=sqlc.arg(version),exam_date=sqlc.arg(exam_date),comment=sqlc.narg(comment),
 updated_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE id=sqlc.arg(id);

-- name: ExamInsertSubmission :exec
INSERT INTO submissions (id,user_id,revision_of) VALUES(sqlc.arg(id),sqlc.arg(user_id),sqlc.narg(revision_of));

-- name: ExamSubmissionOwner :one
SELECT user_id,status FROM submissions WHERE id=sqlc.arg(id);

-- name: ExamDeleteDraftDocuments :exec
UPDATE exams SET deleted_at=strftime('%Y-%m-%dT%H:%M:%SZ','now') WHERE request_id=sqlc.arg(submission_id) AND deleted_at IS NULL;

-- name: ExamUpdateDraftDocuments :exec
UPDATE exams SET module_id=sqlc.arg(module_id),version=sqlc.arg(version),exam_date=sqlc.arg(exam_date),comment=sqlc.narg(comment)
WHERE request_id=sqlc.arg(submission_id) AND deleted_at IS NULL;

-- name: ExamInsertDraftDocument :exec
INSERT INTO exams(id,group_id,user_id,module_id,version,exam_date,comment,edit_version,is_latest,access_key,mime_type,nbytes,checksum,request_id)
VALUES(sqlc.arg(id),sqlc.arg(group_id),sqlc.arg(user_id),sqlc.arg(module_id),sqlc.arg(version),sqlc.arg(exam_date),sqlc.narg(comment),
 sqlc.arg(edit_version),0,sqlc.arg(access_key),'application/pdf',sqlc.arg(nbytes),sqlc.arg(checksum),sqlc.arg(submission_id));
