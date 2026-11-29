-- +goose Up
CREATE TABLE jobs (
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

CREATE INDEX ix_jobs_pending ON jobs(run_at, id) WHERE status = 'pending';

INSERT OR IGNORE INTO jobs (kind, dedupe_key, payload, attempts)
SELECT 'delete_blob', 'blob:' || blob_key, json_object('key', blob_key), 0
FROM archive_blob_cleanup;

INSERT OR IGNORE INTO jobs (kind, dedupe_key, payload, attempts)
SELECT 'delete_blob', 'blob:' || blob_key, json_object('key', blob_key), attempts
FROM meeting_blob_cleanup;

DROP TABLE IF EXISTS archive_blob_cleanup;
DROP TABLE IF EXISTS meeting_blob_cleanup;
DROP TABLE IF EXISTS archive_legacy_copies;
DROP TABLE IF EXISTS discussion_post_links;
DROP TABLE IF EXISTS discussion_post_programs;
DROP TABLE IF EXISTS global_config;
DROP TABLE IF EXISTS historical_meeting_documents;
DROP TABLE IF EXISTS legacy_reference_repairs;
DROP TABLE IF EXISTS notifications;

-- +goose Down
DROP TABLE IF EXISTS jobs;
