-- +goose Up

CREATE TABLE IF NOT EXISTS jobs (
    id         INTEGER PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('mail', 'delete_blob')),
    dedupe_key TEXT UNIQUE,
    payload    TEXT NOT NULL CHECK (json_valid(payload)),
    status     TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'failed')),
    attempts   INTEGER NOT NULL DEFAULT 0,
    run_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
               CHECK (run_at GLOB '????-??-??T??:??:??Z'),
    last_error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
               CHECK (created_at GLOB '????-??-??T??:??:??Z')
) STRICT;

CREATE INDEX IF NOT EXISTS ix_jobs_pending ON jobs(run_at, id) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS ix_jobs_mail ON jobs(id) WHERE kind = 'mail' AND status = 'pending';

-- Migrate all 4 mail outbox tables into the unified jobs queue.
INSERT INTO jobs (kind, payload, created_at)
SELECT 'mail',
       json_object('type', kind, 'user_id', user_id, 'to', recipient, 'name', name, 'link', link),
       created_at
FROM mail_outbox;

INSERT INTO jobs (kind, payload)
SELECT 'mail',
       json_object('type', kind, 'user_id', user_id, 'to', recipient, 'name', name)
FROM account_change_mail;

INSERT OR IGNORE INTO jobs (kind, dedupe_key, payload)
SELECT 'mail',
       'mail:exam_review:' || submission_id || ':' || user_id,
       json_object('type', 'exam_review', 'submission_id', submission_id, 'user_id', user_id)
FROM submission_mail_outbox;

INSERT OR IGNORE INTO jobs (kind, dedupe_key, payload)
SELECT 'mail',
       'mail:exam_decision:' || submission_id,
       json_object('type', 'exam_decision', 'submission_id', submission_id, 'status', status)
FROM submission_decision_mail_outbox;

-- Drop migrated mail outboxes and unused legacy tables.
DROP TABLE IF EXISTS mail_outbox;
DROP TABLE IF EXISTS account_change_mail;
DROP TABLE IF EXISTS submission_mail_outbox;
DROP TABLE IF EXISTS submission_decision_mail_outbox;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS activities;
DROP TABLE IF EXISTS ref_activity_types;
DROP TABLE IF EXISTS notifications;
DROP TABLE IF EXISTS ref_notification_types;

-- Drop views before renaming referenced tables.
DROP VIEW IF EXISTS public_albums;
DROP VIEW IF EXISTS public_photos;
DROP VIEW IF EXISTS archive_placements;

-- Drop redundant UTC format triggers (enforced in Go and inline CHECKs).
DROP TRIGGER IF EXISTS trg_utc_activities_insert;
DROP TRIGGER IF EXISTS trg_utc_activities_update;
DROP TRIGGER IF EXISTS trg_utc_archive_requests_insert;
DROP TRIGGER IF EXISTS trg_utc_archive_requests_update;
DROP TRIGGER IF EXISTS trg_utc_calendar_events_insert;
DROP TRIGGER IF EXISTS trg_utc_calendar_events_update;
DROP TRIGGER IF EXISTS trg_utc_discussion_comments_insert;
DROP TRIGGER IF EXISTS trg_utc_discussion_comments_update;
DROP TRIGGER IF EXISTS trg_utc_discussion_posts_insert;
DROP TRIGGER IF EXISTS trg_utc_discussion_posts_update;
DROP TRIGGER IF EXISTS trg_utc_events_insert;
DROP TRIGGER IF EXISTS trg_utc_events_update;
DROP TRIGGER IF EXISTS trg_utc_global_config_insert;
DROP TRIGGER IF EXISTS trg_utc_global_config_update;
DROP TRIGGER IF EXISTS trg_utc_mail_outbox_insert;
DROP TRIGGER IF EXISTS trg_utc_mail_outbox_update;
DROP TRIGGER IF EXISTS trg_utc_media_insert;
DROP TRIGGER IF EXISTS trg_utc_media_update;
DROP TRIGGER IF EXISTS trg_utc_modules_insert;
DROP TRIGGER IF EXISTS trg_utc_modules_update;
DROP TRIGGER IF EXISTS trg_utc_notifications_insert;
DROP TRIGGER IF EXISTS trg_utc_notifications_update;
DROP TRIGGER IF EXISTS trg_utc_sessions_insert;
DROP TRIGGER IF EXISTS trg_utc_sessions_update;
DROP TRIGGER IF EXISTS trg_utc_user_tokens_insert;
DROP TRIGGER IF EXISTS trg_utc_user_tokens_update;
DROP TRIGGER IF EXISTS trg_utc_users_insert;
DROP TRIGGER IF EXISTS trg_utc_users_update;
DROP TRIGGER IF EXISTS trg_utc_web_sessions_insert;
DROP TRIGGER IF EXISTS trg_utc_web_sessions_update;
DROP TRIGGER IF EXISTS trg_utc_programs_insert;
DROP TRIGGER IF EXISTS trg_utc_programs_update;
DROP TRIGGER IF EXISTS trg_utc_archive_insert;
DROP TRIGGER IF EXISTS trg_utc_archive_update;
DROP TRIGGER IF EXISTS trg_utc_audit_events_insert;
DROP TRIGGER IF EXISTS trg_utc_audit_events_update;
DROP TRIGGER IF EXISTS trg_utc_regulation_documents_insert;
DROP TRIGGER IF EXISTS trg_utc_regulation_documents_update;
DROP TRIGGER IF EXISTS trg_utc_legacy_reference_repairs_insert;
DROP TRIGGER IF EXISTS trg_utc_legacy_reference_repairs_update;

-- Rename tables to short, Go-style canonical names.
ALTER TABLE web_sessions RENAME TO sessions;
ALTER TABLE user_tokens RENAME TO tokens;
ALTER TABLE account_email_changes RENAME TO email_changes;
ALTER TABLE submission_mail_subscriptions RENAME TO mail_subs;

ALTER TABLE events RENAME TO albums;
ALTER TABLE media RENAME TO photos;
ALTER TABLE calendar_events RENAME TO events;

ALTER TABLE discussion_posts RENAME TO posts;
ALTER TABLE discussion_post_tags RENAME TO tags;
ALTER TABLE discussion_comments RENAME TO comments;
ALTER TABLE discussion_votes RENAME TO post_votes;
ALTER TABLE discussion_comment_votes RENAME TO comment_votes;

ALTER TABLE archive RENAME TO exams;
ALTER TABLE archive_requests RENAME TO submissions;
ALTER TABLE archive_assignments RENAME TO exam_modules;
ALTER TABLE archive_objects RENAME TO blobs;
ALTER TABLE archive_group_aliases RENAME TO exam_group_aliases;
ALTER TABLE archive_entry_aliases RENAME TO exam_aliases;
ALTER TABLE user_archive_preferences RENAME TO exam_prefs;
ALTER TABLE regulation_documents RENAME TO regulations;
ALTER TABLE program_versions RENAME TO versions;

ALTER TABLE meeting_publications RENAME TO meetings;
ALTER TABLE published_meetings RENAME TO meeting_dates;
ALTER TABLE organizations RENAME TO orgs;
ALTER TABLE "functions" RENAME TO roles;
ALTER TABLE user_functions RENAME TO members;
ALTER TABLE organization RENAME TO settings;
ALTER TABLE audit_events RENAME TO audit;

-- Recreate views on normalized table names.
CREATE VIEW public_photos AS
SELECT m.id, m.event_id, COALESCE(m.title, '') AS title,
       COALESCE(m.description, '') AS description, m.access_key, m.mime_type,
       m.nbytes, m.created_at, m.homepage_visible,
       e.title AS album_title, e.created_at AS album_created_at
FROM photos m JOIN albums e ON e.id = m.event_id
WHERE m.deleted_at IS NULL AND e.deleted_at IS NULL
  AND m.mime_type IN ('image/jpeg', 'image/png', 'image/gif', 'image/webp', 'image/bmp');

CREATE VIEW public_albums AS
SELECT e.id, e.title, COALESCE(e.cover_path, '') AS cover_path, e.created_at,
       (SELECT COUNT(*) FROM public_photos p WHERE p.event_id = e.id) AS photo_count,
       (SELECT p.id FROM public_photos p WHERE p.event_id = e.id
        ORDER BY p.created_at DESC, p.id DESC LIMIT 1) AS photo_id
FROM albums e
WHERE e.deleted_at IS NULL AND EXISTS (SELECT 1 FROM public_photos p WHERE p.event_id = e.id);

CREATE VIEW archive_placements AS
SELECT archive_id, module_id, version FROM exam_modules
UNION ALL
SELECT a.id, a.module_id, a.version FROM exams a
WHERE NOT EXISTS (SELECT 1 FROM exam_modules b WHERE b.archive_id = a.id)
  AND NOT EXISTS (SELECT 1 FROM exam_aliases x WHERE x.legacy_id = a.id AND x.canonical_id != a.id);

-- +goose Down
SELECT 1;
