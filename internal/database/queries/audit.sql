-- name: InsertAuditEvent :exec
INSERT INTO audit_events (occurred_at, event, outcome, actor_user_id, user_id, request_id, method, route, details)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?);

-- name: ListAuditOptions :many
SELECT DISTINCT event, outcome FROM audit_events ORDER BY event, outcome;

-- name: CountAuditEntries :one
SELECT count(*) FROM audit_events e
	LEFT JOIN users a ON a.id=e.actor_user_id AND a.deleted_at IS NULL
	LEFT JOIN public_ids ap ON ap.namespace='users' AND ap.record_id=CAST(a.id AS TEXT) AND ap.retired=0
	LEFT JOIN users u ON u.id=e.user_id AND u.deleted_at IS NULL
	LEFT JOIN public_ids up ON up.namespace='users' AND up.record_id=CAST(u.id AS TEXT) AND up.retired=0
WHERE (CAST(sqlc.arg(event_filter) AS TEXT) = '' OR e.event = sqlc.arg(event_filter))
  AND (CAST(sqlc.arg(outcome_filter) AS TEXT) = '' OR e.outcome = sqlc.arg(outcome_filter))
  AND (CAST(sqlc.arg(search) AS TEXT) = '' OR instr(lower(e.event), sqlc.arg(search)) > 0
    OR instr(lower(coalesce(a.name, '')), sqlc.arg(search)) > 0
    OR instr(lower(coalesce(a.email, '')), sqlc.arg(search)) > 0
    OR instr(lower(coalesce(u.name, '')), sqlc.arg(search)) > 0
    OR instr(lower(coalesce(u.email, '')), sqlc.arg(search)) > 0);

-- name: ListAuditEntries :many
SELECT e.occurred_at, e.event, e.outcome,
  COALESCE(e.actor_user_id, 0) AS actor_id, COALESCE(a.name, '') AS actor_name,
  COALESCE(ap.public_id, '') AS actor_public_id,
  COALESCE(e.user_id, 0) AS user_id, COALESCE(u.name, '') AS user_name,
  COALESCE(up.public_id, '') AS user_public_id
FROM audit_events e
	LEFT JOIN users a ON a.id=e.actor_user_id AND a.deleted_at IS NULL
	LEFT JOIN public_ids ap ON ap.namespace='users' AND ap.record_id=CAST(a.id AS TEXT) AND ap.retired=0
	LEFT JOIN users u ON u.id=e.user_id AND u.deleted_at IS NULL
	LEFT JOIN public_ids up ON up.namespace='users' AND up.record_id=CAST(u.id AS TEXT) AND up.retired=0
WHERE (CAST(sqlc.arg(event_filter) AS TEXT) = '' OR e.event = sqlc.arg(event_filter))
  AND (CAST(sqlc.arg(outcome_filter) AS TEXT) = '' OR e.outcome = sqlc.arg(outcome_filter))
  AND (CAST(sqlc.arg(search) AS TEXT) = '' OR instr(lower(e.event), sqlc.arg(search)) > 0
    OR instr(lower(coalesce(a.name, '')), sqlc.arg(search)) > 0
    OR instr(lower(coalesce(a.email, '')), sqlc.arg(search)) > 0
    OR instr(lower(coalesce(u.name, '')), sqlc.arg(search)) > 0
    OR instr(lower(coalesce(u.email, '')), sqlc.arg(search)) > 0)
ORDER BY e.occurred_at DESC, e.id DESC LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: ListEditorialOptions :many
WITH editorial AS (
 SELECT e.id,e.occurred_at,e.event,e.outcome,
 CASE WHEN e.event IN ('submission.submitted','submission.reviewed','submission.edited')
 THEN COALESCE((SELECT group_concat(DISTINCT m.name) FROM archive a JOIN modules m ON m.id=a.module_id WHERE a.request_id=r.id AND a.deleted_at IS NULL),'Einreichung')
 ELSE COALESCE(CAST(json_extract(e.details,'$.content_label') AS TEXT),'') END AS content,
 CASE WHEN e.event IN ('submission.submitted','submission.reviewed','submission.edited') THEN '/admin/submissions/' || ref.public_id
 ELSE COALESCE(CAST(json_extract(e.details,'$.content_url') AS TEXT),'') END AS content_url
 FROM audit_events e
 LEFT JOIN public_ids ref ON ref.namespace='submissions' AND ref.public_id=json_extract(e.details,'$.submission_id') AND ref.retired=0
 LEFT JOIN archive_requests r ON CAST(r.id AS TEXT)=ref.record_id
 WHERE (e.event IN ('submission.submitted','submission.reviewed','submission.edited') AND r.status!='draft')
 OR e.event IN ('content.news_saved','content.discussion_saved','content.comment_edited','content.event_saved','content.meeting_published','content.photo_visibility','content.member_saved','content.function_saved','content.settings_saved')
)
SELECT DISTINCT event, outcome FROM editorial ORDER BY event, outcome;

-- name: CountEditorialEntries :one
WITH editorial AS (
 SELECT e.id,e.occurred_at,e.event,e.outcome,
 CASE WHEN e.event IN ('submission.submitted','submission.reviewed','submission.edited')
 THEN COALESCE((SELECT group_concat(DISTINCT m.name) FROM archive a JOIN modules m ON m.id=a.module_id WHERE a.request_id=r.id AND a.deleted_at IS NULL),'Einreichung')
 ELSE COALESCE(CAST(json_extract(e.details,'$.content_label') AS TEXT),'') END AS content,
 CASE WHEN e.event IN ('submission.submitted','submission.reviewed','submission.edited') THEN '/admin/submissions/' || ref.public_id
 ELSE COALESCE(CAST(json_extract(e.details,'$.content_url') AS TEXT),'') END AS content_url
 FROM audit_events e
 LEFT JOIN public_ids ref ON ref.namespace='submissions' AND ref.public_id=json_extract(e.details,'$.submission_id') AND ref.retired=0
 LEFT JOIN archive_requests r ON CAST(r.id AS TEXT)=ref.record_id
 WHERE (e.event IN ('submission.submitted','submission.reviewed','submission.edited') AND r.status!='draft')
 OR e.event IN ('content.news_saved','content.discussion_saved','content.comment_edited','content.event_saved','content.meeting_published','content.photo_visibility','content.member_saved','content.function_saved','content.settings_saved')
)
SELECT count(*) FROM editorial
WHERE (CAST(sqlc.arg(event_filter) AS TEXT) = '' OR event = sqlc.arg(event_filter))
  AND (CAST(sqlc.arg(outcome_filter) AS TEXT) = '' OR outcome = sqlc.arg(outcome_filter))
  AND (CAST(sqlc.arg(search) AS TEXT) = '' OR instr(lower(event), sqlc.arg(search)) > 0
    OR instr(lower(content), sqlc.arg(search)) > 0);

-- name: ListEditorialEntries :many
WITH editorial AS (
 SELECT e.id,e.occurred_at,e.event,e.outcome,
 CASE WHEN e.event IN ('submission.submitted','submission.reviewed','submission.edited')
 THEN COALESCE((SELECT group_concat(DISTINCT m.name) FROM archive a JOIN modules m ON m.id=a.module_id WHERE a.request_id=r.id AND a.deleted_at IS NULL),'Einreichung')
 ELSE COALESCE(CAST(json_extract(e.details,'$.content_label') AS TEXT),'') END AS content,
 CASE WHEN e.event IN ('submission.submitted','submission.reviewed','submission.edited') THEN '/admin/submissions/' || ref.public_id
 ELSE COALESCE(CAST(json_extract(e.details,'$.content_url') AS TEXT),'') END AS content_url
 FROM audit_events e
 LEFT JOIN public_ids ref ON ref.namespace='submissions' AND ref.public_id=json_extract(e.details,'$.submission_id') AND ref.retired=0
 LEFT JOIN archive_requests r ON CAST(r.id AS TEXT)=ref.record_id
 WHERE (e.event IN ('submission.submitted','submission.reviewed','submission.edited') AND r.status!='draft')
 OR e.event IN ('content.news_saved','content.discussion_saved','content.comment_edited','content.event_saved','content.meeting_published','content.photo_visibility','content.member_saved','content.function_saved','content.settings_saved')
)
SELECT occurred_at, event, outcome, CAST(content AS TEXT) AS content, CAST(content_url AS TEXT) AS content_url FROM editorial
WHERE (CAST(sqlc.arg(event_filter) AS TEXT) = '' OR event = sqlc.arg(event_filter))
  AND (CAST(sqlc.arg(outcome_filter) AS TEXT) = '' OR outcome = sqlc.arg(outcome_filter))
  AND (CAST(sqlc.arg(search) AS TEXT) = '' OR instr(lower(event), sqlc.arg(search)) > 0
    OR instr(lower(content), sqlc.arg(search)) > 0)
ORDER BY occurred_at DESC, id DESC LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);
