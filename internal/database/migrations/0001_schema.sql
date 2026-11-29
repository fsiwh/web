-- +goose Up

CREATE TABLE ref_user_roles (
    role TEXT PRIMARY KEY
) STRICT;

CREATE TABLE ref_discussion_types (
    type TEXT PRIMARY KEY
) STRICT;

CREATE TABLE ref_notification_types (
    type TEXT PRIMARY KEY
) STRICT;

CREATE TABLE ref_activity_types (
    type TEXT PRIMARY KEY
) STRICT;

CREATE TABLE modules (
    id         INTEGER PRIMARY KEY,
    program_id INTEGER NOT NULL REFERENCES programs(id) ON DELETE RESTRICT,
    name       TEXT NOT NULL,
    alias      TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT,
    UNIQUE(program_id, name)
) STRICT;

CREATE TABLE sessions (
    id         TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    user_agent TEXT,
    ip_address TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    last_seen  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    expires_at TEXT NOT NULL
) STRICT;

CREATE TABLE events (
    id         INTEGER PRIMARY KEY,
    title      TEXT NOT NULL,
    cover_path TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT
) STRICT;

CREATE TABLE media (
    id          INTEGER PRIMARY KEY,
    event_id    INTEGER NOT NULL REFERENCES events(id) ON DELETE RESTRICT,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    title       TEXT,
    description TEXT,
    access_key  TEXT NOT NULL UNIQUE,
    mime_type   TEXT NOT NULL,
    nbytes      INTEGER NOT NULL,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at  TEXT
, homepage_visible INTEGER NOT NULL DEFAULT 0 CHECK (homepage_visible IN (0,1))) STRICT;

CREATE TABLE discussion_posts (
    id         INTEGER PRIMARY KEY,
    title      TEXT NOT NULL,
    body       TEXT NOT NULL,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    pinned     INTEGER NOT NULL DEFAULT 0 CHECK (pinned IN (0,1)),
    type       TEXT NOT NULL DEFAULT 'discussion' REFERENCES ref_discussion_types(type),
    event_date TEXT,
    location   TEXT,
    image_url  TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT
, body_format TEXT NOT NULL DEFAULT 'plain' CHECK (body_format IN ('plain', 'html'))) STRICT;

CREATE TABLE discussion_post_programs (
    post_id    INTEGER NOT NULL REFERENCES discussion_posts(id) ON DELETE CASCADE,
    program_id INTEGER NOT NULL REFERENCES programs(id) ON DELETE RESTRICT,
    PRIMARY KEY (post_id, program_id)
) STRICT;

CREATE TABLE discussion_post_tags (
    post_id INTEGER NOT NULL REFERENCES discussion_posts(id) ON DELETE CASCADE,
    tag     TEXT NOT NULL,
    PRIMARY KEY (post_id, tag)
) STRICT;

CREATE TABLE discussion_post_links (
    id      INTEGER PRIMARY KEY,
    post_id INTEGER NOT NULL REFERENCES discussion_posts(id) ON DELETE CASCADE,
    url     TEXT NOT NULL,
    label   TEXT
) STRICT;

CREATE TABLE discussion_comments (
    id         INTEGER PRIMARY KEY,
    post_id    INTEGER NOT NULL REFERENCES discussion_posts(id) ON DELETE RESTRICT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    parent_id  INTEGER REFERENCES discussion_comments(id) ON DELETE RESTRICT,
    text       TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT
) STRICT;

CREATE TABLE discussion_votes (
    post_id INTEGER NOT NULL REFERENCES discussion_posts(id) ON DELETE RESTRICT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    vote    INTEGER NOT NULL CHECK (vote IN (1, -1)),
    PRIMARY KEY (post_id, user_id)
) STRICT;

CREATE TABLE discussion_comment_votes (
    comment_id INTEGER NOT NULL REFERENCES discussion_comments(id) ON DELETE RESTRICT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    vote       INTEGER NOT NULL CHECK (vote IN (1, -1)),
    PRIMARY KEY (comment_id, user_id)
) STRICT;

CREATE TABLE notifications (
    id         INTEGER PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    title      TEXT NOT NULL,
    message    TEXT NOT NULL,
    type       TEXT NOT NULL REFERENCES ref_notification_types(type),
    link       TEXT NOT NULL,
    read       INTEGER NOT NULL DEFAULT 0 CHECK (read IN (0,1)),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT
) STRICT;

CREATE TABLE activities (
    id          INTEGER PRIMARY KEY,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    type        TEXT NOT NULL REFERENCES ref_activity_types(type),
    target_id   TEXT NOT NULL,
    target_name TEXT,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at  TEXT
) STRICT;

CREATE TABLE global_config (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    office_occupied INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
) STRICT;

CREATE TABLE web_sessions (
    id TEXT PRIMARY KEY,
    user_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL
, idle_expires_at TEXT, remembered INTEGER NOT NULL DEFAULT 0 CHECK (remembered IN (0,1)), login_role TEXT NOT NULL DEFAULT '') STRICT;

CREATE TABLE user_tokens (
    id TEXT PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('verify', 'reset')),
    expires_at TEXT NOT NULL,
    UNIQUE(user_id, kind)
) STRICT;

CREATE TABLE mail_outbox (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('verify', 'reset')),
    recipient TEXT NOT NULL,
    name TEXT NOT NULL,
    link TEXT NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
) STRICT;

CREATE TABLE archive_requests (
    id TEXT PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id),
    status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'pending', 'approved', 'rejected')),
    revision_of INTEGER REFERENCES archive(id),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    submitted_at TEXT,
    reviewed_at TEXT,
    reviewed_by INTEGER REFERENCES users(id)
) STRICT;

CREATE TABLE "functions" (
    id TEXT PRIMARY KEY,
    group_name TEXT NOT NULL CHECK(group_name IN ('board','departments','project')),
    title TEXT NOT NULL,
    email TEXT NOT NULL DEFAULT '',
    position INTEGER NOT NULL
, organization_id INTEGER NOT NULL DEFAULT 1 REFERENCES organizations(id) ON DELETE RESTRICT) STRICT;

CREATE TABLE meeting_publications (
    id TEXT PRIMARY KEY,
    owner TEXT NOT NULL CHECK(length(owner) > 0),
    date TEXT NOT NULL,
    number INTEGER NOT NULL,
    kind TEXT NOT NULL,
    filename TEXT NOT NULL,
    blob_key TEXT NOT NULL UNIQUE,
    bytes INTEGER NOT NULL CHECK(bytes >= 0 AND bytes <= 8388608),
    sha256 TEXT NOT NULL,
    published INTEGER NOT NULL DEFAULT 0 CHECK(published IN (0, 1))
) STRICT;

CREATE TABLE published_meetings (
    year INTEGER NOT NULL,
    number INTEGER NOT NULL,
    date TEXT NOT NULL UNIQUE,
    PRIMARY KEY(year, number)
) STRICT;

CREATE TABLE meeting_blob_cleanup (
    blob_key TEXT PRIMARY KEY,
    attempts INTEGER NOT NULL DEFAULT 0
) STRICT;

CREATE TABLE study_programs (id INTEGER PRIMARY KEY,name TEXT NOT NULL UNIQUE) STRICT;

CREATE TABLE program_qualifications (
    legacy_program_id INTEGER PRIMARY KEY REFERENCES programs(id) ON DELETE RESTRICT,
    study_program_id INTEGER NOT NULL REFERENCES study_programs(id) ON DELETE RESTRICT,
    degree TEXT NOT NULL CHECK(degree IN ('Bachelor','Master',''))
) STRICT;

CREATE TABLE archive_objects (
    checksum TEXT PRIMARY KEY,
    blob_key TEXT NOT NULL UNIQUE,
    nbytes INTEGER NOT NULL CHECK(nbytes >= 0)
) STRICT;

CREATE TABLE archive_group_aliases (
    group_id INTEGER PRIMARY KEY,
    canonical_group_id INTEGER NOT NULL
) STRICT;

CREATE TABLE archive_entry_aliases (
    legacy_id INTEGER PRIMARY KEY REFERENCES archive(id) ON DELETE CASCADE,
    canonical_id INTEGER NOT NULL REFERENCES archive(id) ON DELETE RESTRICT
) STRICT;

CREATE TABLE archive_legacy_copies (
    blob_key TEXT PRIMARY KEY,
    checksum TEXT NOT NULL REFERENCES archive_objects(checksum) ON DELETE CASCADE
) STRICT;

CREATE TABLE archive_blob_cleanup (blob_key TEXT PRIMARY KEY) STRICT;

CREATE TABLE user_archive_preferences (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    programs TEXT NOT NULL CHECK(json_valid(programs) AND json_type(programs)='array'),
    degrees TEXT NOT NULL CHECK(json_valid(degrees) AND json_type(degrees)='array'),
    versions TEXT NOT NULL CHECK(json_valid(versions) AND json_type(versions)='array')
) STRICT;

CREATE TABLE calendar_events (
  id INTEGER PRIMARY KEY,
  title TEXT NOT NULL,
  body TEXT NOT NULL,
  body_format TEXT NOT NULL DEFAULT 'plain' CHECK(body_format IN ('plain','html')),
  event_date TEXT NOT NULL DEFAULT '',
  location TEXT NOT NULL DEFAULT '',
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
  cover_key TEXT NOT NULL DEFAULT '',
  cover_alt TEXT NOT NULL DEFAULT '',
  cover_width INTEGER NOT NULL DEFAULT 0,
  cover_height INTEGER NOT NULL DEFAULT 0,
  legacy_post_id INTEGER UNIQUE REFERENCES discussion_posts(id) ON DELETE RESTRICT,
  created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
  deleted_at TEXT
, source_url TEXT NOT NULL DEFAULT '', source_published_at TEXT NOT NULL DEFAULT '', source_status TEXT NOT NULL DEFAULT '', gallery_album_id INTEGER REFERENCES events(id) ON DELETE RESTRICT, gallery_cover_id INTEGER REFERENCES media(id) ON DELETE RESTRICT) STRICT;

CREATE TABLE "users" (
    id                 INTEGER PRIMARY KEY,
    email              TEXT NOT NULL UNIQUE,
    name               TEXT NOT NULL,
    password           TEXT NOT NULL,
    role               TEXT NOT NULL DEFAULT 'user' REFERENCES ref_user_roles(role),
    active             INTEGER NOT NULL DEFAULT 0 CHECK (active IN (0,1)),
    verified           INTEGER NOT NULL DEFAULT 0 CHECK (verified IN (0,1)),
    verified_at        TEXT,
    verification_token TEXT,
    program_id         INTEGER REFERENCES programs(id) ON DELETE RESTRICT,
    theme              TEXT NOT NULL DEFAULT 'system' CHECK (theme IN ('light', 'dark', 'system')),
    private            INTEGER NOT NULL DEFAULT 0 CHECK (private IN (0,1)),
    avatar_url         TEXT,
    created_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at         TEXT,
    password_reset_token TEXT,
    password_reset_expires TEXT
, public_email TEXT NOT NULL DEFAULT '', public_name TEXT NOT NULL DEFAULT '', invitation_pending INTEGER NOT NULL DEFAULT 0 CHECK(invitation_pending IN (0,1))) STRICT;

CREATE TABLE organization (
    id INTEGER PRIMARY KEY CHECK(id=1),
    data TEXT NOT NULL CHECK(json_valid(data))
) STRICT;

CREATE TABLE historical_meeting_documents (
    file TEXT PRIMARY KEY,
    year INTEGER NOT NULL,
    number INTEGER NOT NULL,
    date TEXT NOT NULL,
    kind TEXT NOT NULL,
    note TEXT NOT NULL,
    bytes INTEGER NOT NULL,
    sha256 TEXT NOT NULL,
    sources TEXT NOT NULL CHECK(json_valid(sources)),
    blob_key TEXT NOT NULL UNIQUE
) STRICT;

CREATE TABLE public_ids (
		namespace TEXT NOT NULL CHECK(length(namespace)>0),
		record_id TEXT NOT NULL CHECK(length(record_id)>0),
		public_id TEXT NOT NULL CHECK(length(public_id)=11 AND public_id NOT GLOB '*[^A-Za-z0-9_-]*' AND substr(public_id,11,1) GLOB '[AEIMQUYcgkosw048]'),
		retired INTEGER NOT NULL DEFAULT 0 CHECK(retired IN (0,1)),
		UNIQUE(namespace,record_id),
		UNIQUE(namespace,public_id)
	) STRICT;

CREATE TABLE public_id_sequences (
		namespace TEXT PRIMARY KEY,
		last_id INTEGER NOT NULL CHECK(last_id>=0)
	) STRICT;

CREATE TABLE "programs" (
		id INTEGER PRIMARY KEY,
		name TEXT NOT NULL,
		created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
		deleted_at TEXT
	) STRICT;

CREATE TABLE "program_versions"(
    program_id INTEGER NOT NULL REFERENCES programs(id) ON DELETE RESTRICT,
    name TEXT NOT NULL CHECK(length(name) = 4 AND name GLOB '[0-9][0-9][0-9][0-9]'),
    PRIMARY KEY (program_id, name)
) STRICT;

CREATE TABLE "archive"(
    id           INTEGER PRIMARY KEY,
    group_id     INTEGER NOT NULL,
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    module_id    INTEGER NOT NULL REFERENCES modules(id) ON DELETE RESTRICT,
    version      TEXT NOT NULL CHECK(length(version) = 4 AND version GLOB '[0-9][0-9][0-9][0-9]'),
    exam_date    TEXT NOT NULL,
    comment      TEXT,
    edit_version INTEGER NOT NULL DEFAULT 1,
    is_latest    INTEGER NOT NULL DEFAULT 1 CHECK (is_latest IN (0,1)),
    access_key   TEXT NOT NULL UNIQUE,
    mime_type    TEXT NOT NULL CHECK (mime_type IN ('application/pdf')),
    nbytes       INTEGER NOT NULL,
    checksum     TEXT NOT NULL,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at   TEXT
, request_id TEXT REFERENCES archive_requests(id)) STRICT;

CREATE TABLE "archive_assignments"(
    archive_id INTEGER NOT NULL REFERENCES archive(id) ON DELETE CASCADE,
    module_id INTEGER NOT NULL REFERENCES modules(id) ON DELETE RESTRICT,
    version TEXT NOT NULL CHECK(length(version) = 4 AND version GLOB '[0-9][0-9][0-9][0-9]'),
    PRIMARY KEY(archive_id,module_id,version)
) STRICT;

CREATE TABLE submission_mail_subscriptions (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE
) STRICT;

CREATE TABLE submission_mail_outbox (
    submission_id TEXT NOT NULL REFERENCES archive_requests(id) ON DELETE CASCADE,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    PRIMARY KEY (submission_id, user_id)
) STRICT;

CREATE TABLE audit_events (
    id INTEGER PRIMARY KEY,
    occurred_at TEXT NOT NULL,
    event TEXT NOT NULL,
    outcome TEXT NOT NULL,
    actor_user_id INTEGER,
    user_id INTEGER,
    request_id TEXT NOT NULL DEFAULT '',
    method TEXT NOT NULL DEFAULT '',
    route TEXT NOT NULL DEFAULT '',
    details TEXT NOT NULL DEFAULT '{}' CHECK (json_valid(details))
) STRICT;

CREATE TABLE submission_decision_mail_outbox (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    submission_id TEXT NOT NULL UNIQUE REFERENCES archive_requests(id) ON DELETE CASCADE,
    status TEXT NOT NULL CHECK (status IN ('approved', 'rejected'))
) STRICT;

CREATE TABLE regulation_documents (
    id TEXT PRIMARY KEY,
    source_url TEXT NOT NULL UNIQUE,
    filename TEXT NOT NULL,
    blob_key TEXT NOT NULL UNIQUE,
    sha256 TEXT NOT NULL,
    nbytes INTEGER NOT NULL CHECK(nbytes>0),
    imported_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now'))
);

CREATE TABLE organizations (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE) STRICT;

CREATE TABLE user_functions (
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			function_id TEXT NOT NULL REFERENCES functions(id) ON DELETE CASCADE,
			position INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY(user_id,function_id)
		) STRICT;

CREATE TABLE account_email_changes (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    token_id TEXT NOT NULL UNIQUE REFERENCES user_tokens(id) ON DELETE CASCADE,
    email TEXT NOT NULL,
    previous_email TEXT NOT NULL
) STRICT;

CREATE TABLE account_change_mail (
    id INTEGER PRIMARY KEY,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK(kind IN ('password_changed','email_changed')),
    recipient TEXT NOT NULL,
    name TEXT NOT NULL
) STRICT;

CREATE TABLE legacy_reference_repairs (
    source_table TEXT NOT NULL CHECK(source_table IN ('users','notifications')),
    record_id INTEGER NOT NULL,
    original TEXT NOT NULL CHECK(json_valid(original)),
    recorded_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ','now')),
    PRIMARY KEY(source_table,record_id)
) STRICT;

CREATE INDEX idx_modules_deleted_at ON modules(deleted_at) WHERE deleted_at IS NULL;

CREATE INDEX idx_events_deleted_at ON events(deleted_at) WHERE deleted_at IS NULL;

CREATE INDEX idx_media_deleted_at ON media(deleted_at) WHERE deleted_at IS NULL;

CREATE INDEX idx_discussion_posts_deleted_at ON discussion_posts(deleted_at) WHERE deleted_at IS NULL;

CREATE INDEX idx_discussion_comments_deleted_at ON discussion_comments(deleted_at) WHERE deleted_at IS NULL;

CREATE INDEX idx_notifications_deleted_at ON notifications(deleted_at) WHERE deleted_at IS NULL;

CREATE INDEX idx_activities_deleted_at ON activities(deleted_at) WHERE deleted_at IS NULL;

CREATE INDEX web_sessions_user ON web_sessions(user_id);

CREATE INDEX web_sessions_expiry ON web_sessions(expires_at);

CREATE INDEX archive_requests_owner ON archive_requests(user_id, created_at);

CREATE INDEX archive_requests_status ON archive_requests(status, submitted_at);

CREATE UNIQUE INDEX calendar_events_source ON calendar_events(source_url) WHERE source_url != '';

CREATE INDEX media_album_order ON media(event_id,created_at DESC,id DESC) WHERE deleted_at IS NULL;

CREATE INDEX discussion_posts_type_order ON discussion_posts(type,pinned DESC,created_at DESC,id DESC) WHERE deleted_at IS NULL;

CREATE INDEX discussion_posts_author_order ON discussion_posts(user_id,pinned DESC,created_at DESC,id DESC) WHERE deleted_at IS NULL;

CREATE INDEX discussion_comments_post_order ON discussion_comments(post_id,created_at DESC,id DESC) WHERE deleted_at IS NULL;

CREATE INDEX idx_users_deleted_at ON users(deleted_at) WHERE deleted_at IS NULL;

CREATE UNIQUE INDEX public_ids_document_path ON public_ids(public_id)
		WHERE namespace IN ('publications','historical_documents');

CREATE INDEX programs_name ON programs(name);

CREATE INDEX idx_programs_deleted_at ON programs(deleted_at) WHERE deleted_at IS NULL;

CREATE INDEX archive_request ON archive(request_id);

CREATE INDEX idx_archive_deleted_at ON archive(deleted_at) WHERE deleted_at IS NULL;

CREATE INDEX idx_archive_group_id ON archive(group_id);

CREATE INDEX media_homepage_photos ON media(created_at DESC,id DESC)
WHERE deleted_at IS NULL AND homepage_visible=1;

CREATE INDEX idx_audit_events_user ON audit_events(user_id, occurred_at);

CREATE INDEX idx_audit_events_actor ON audit_events(actor_user_id, occurred_at);

CREATE INDEX idx_audit_events_event ON audit_events(event, occurred_at);

CREATE INDEX idx_audit_events_request ON audit_events(request_id) WHERE request_id != '';

CREATE UNIQUE INDEX users_email_nocase ON users(email COLLATE NOCASE);

CREATE UNIQUE INDEX functions_name ON functions(organization_id,group_name,title);

CREATE INDEX user_functions_function ON user_functions(function_id,position);

CREATE VIEW archive_placements AS
SELECT archive_id,module_id,version FROM archive_assignments
UNION ALL
SELECT a.id,a.module_id,a.version FROM archive a
WHERE NOT EXISTS(SELECT 1 FROM archive_assignments b WHERE b.archive_id=a.id)
  AND NOT EXISTS(SELECT 1 FROM archive_entry_aliases x WHERE x.legacy_id=a.id AND x.canonical_id!=a.id);

CREATE VIEW public_photos AS
SELECT m.id, m.event_id, COALESCE(m.title, '') AS title,
       COALESCE(m.description, '') AS description, m.access_key, m.mime_type,
       m.nbytes, m.created_at, m.homepage_visible,
       e.title AS album_title, e.created_at AS album_created_at
FROM media m JOIN events e ON e.id = m.event_id
WHERE m.deleted_at IS NULL AND e.deleted_at IS NULL
  AND m.mime_type IN ('image/jpeg', 'image/png', 'image/gif', 'image/webp', 'image/bmp');

CREATE VIEW public_albums AS
SELECT e.id, e.title, COALESCE(e.cover_path, '') AS cover_path, e.created_at,
       (SELECT COUNT(*) FROM public_photos p WHERE p.event_id = e.id) AS photo_count,
       (SELECT p.id FROM public_photos p WHERE p.event_id = e.id
        ORDER BY p.created_at DESC, p.id DESC LIMIT 1) AS photo_id
FROM events e
WHERE e.deleted_at IS NULL AND EXISTS (SELECT 1 FROM public_photos p WHERE p.event_id = e.id);

-- +goose StatementBegin
CREATE TRIGGER trg_modules_updated_at AFTER UPDATE ON modules BEGIN
    UPDATE modules SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_events_updated_at AFTER UPDATE ON events BEGIN
    UPDATE events SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_media_updated_at AFTER UPDATE ON media BEGIN
    UPDATE media SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_discussion_posts_updated_at AFTER UPDATE ON discussion_posts BEGIN
    UPDATE discussion_posts SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_discussion_comments_updated_at AFTER UPDATE ON discussion_comments BEGIN
    UPDATE discussion_comments SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_notifications_updated_at AFTER UPDATE ON notifications BEGIN
    UPDATE notifications SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_activities_updated_at AFTER UPDATE ON activities BEGIN
    UPDATE activities SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_global_config_updated_at AFTER UPDATE ON global_config BEGIN
    UPDATE global_config SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_users_updated_at AFTER UPDATE ON users BEGIN
    UPDATE users SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_legal_responsibility_revision AFTER UPDATE OF email,group_name ON "functions"
WHEN (OLD.email IS NOT NEW.email OR OLD.group_name IS NOT NEW.group_name)
AND NEW.id=(SELECT json_extract(data,'$.ChairResponsibility') FROM organization WHERE id=1)
BEGIN
    UPDATE organization SET data=json_set(data,'$.LegalUpdated',strftime('%Y-%m-%d','now')) WHERE id=1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_activities_insert" BEFORE INSERT ON "activities" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_activities_update" BEFORE UPDATE ON "activities" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_archive_requests_insert" BEFORE INSERT ON "archive_requests" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."submitted_at" IS NULL OR NEW."submitted_at"='' OR (typeof(NEW."submitted_at")='text' AND length(NEW."submitted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."submitted_at",'+0 seconds') IS NEW."submitted_at")) OR NOT (NEW."reviewed_at" IS NULL OR NEW."reviewed_at"='' OR (typeof(NEW."reviewed_at")='text' AND length(NEW."reviewed_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."reviewed_at",'+0 seconds') IS NEW."reviewed_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_archive_requests_update" BEFORE UPDATE ON "archive_requests" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."submitted_at" IS NULL OR NEW."submitted_at"='' OR (typeof(NEW."submitted_at")='text' AND length(NEW."submitted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."submitted_at",'+0 seconds') IS NEW."submitted_at")) OR NOT (NEW."reviewed_at" IS NULL OR NEW."reviewed_at"='' OR (typeof(NEW."reviewed_at")='text' AND length(NEW."reviewed_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."reviewed_at",'+0 seconds') IS NEW."reviewed_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_calendar_events_insert" BEFORE INSERT ON "calendar_events" WHEN NOT (NEW."event_date" IS NULL OR NEW."event_date"='' OR (typeof(NEW."event_date")='text' AND length(NEW."event_date")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."event_date",'+0 seconds') IS NEW."event_date") OR (typeof(NEW."event_date")='text' AND length(NEW."event_date")=10 AND strftime('%Y-%m-%d',NEW."event_date",'+0 days') IS NEW."event_date")) OR NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) OR NOT (NEW."source_published_at" IS NULL OR NEW."source_published_at"='' OR (typeof(NEW."source_published_at")='text' AND length(NEW."source_published_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."source_published_at",'+0 seconds') IS NEW."source_published_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_calendar_events_update" BEFORE UPDATE ON "calendar_events" WHEN NOT (NEW."event_date" IS NULL OR NEW."event_date"='' OR (typeof(NEW."event_date")='text' AND length(NEW."event_date")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."event_date",'+0 seconds') IS NEW."event_date") OR (typeof(NEW."event_date")='text' AND length(NEW."event_date")=10 AND strftime('%Y-%m-%d',NEW."event_date",'+0 days') IS NEW."event_date")) OR NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) OR NOT (NEW."source_published_at" IS NULL OR NEW."source_published_at"='' OR (typeof(NEW."source_published_at")='text' AND length(NEW."source_published_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."source_published_at",'+0 seconds') IS NEW."source_published_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_discussion_comments_insert" BEFORE INSERT ON "discussion_comments" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_discussion_comments_update" BEFORE UPDATE ON "discussion_comments" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_discussion_posts_insert" BEFORE INSERT ON "discussion_posts" WHEN NOT (NEW."event_date" IS NULL OR NEW."event_date"='' OR (typeof(NEW."event_date")='text' AND length(NEW."event_date")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."event_date",'+0 seconds') IS NEW."event_date") OR (typeof(NEW."event_date")='text' AND length(NEW."event_date")=10 AND strftime('%Y-%m-%d',NEW."event_date",'+0 days') IS NEW."event_date")) OR NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_discussion_posts_update" BEFORE UPDATE ON "discussion_posts" WHEN NOT (NEW."event_date" IS NULL OR NEW."event_date"='' OR (typeof(NEW."event_date")='text' AND length(NEW."event_date")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."event_date",'+0 seconds') IS NEW."event_date") OR (typeof(NEW."event_date")='text' AND length(NEW."event_date")=10 AND strftime('%Y-%m-%d',NEW."event_date",'+0 days') IS NEW."event_date")) OR NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_events_insert" BEFORE INSERT ON "events" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_events_update" BEFORE UPDATE ON "events" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_global_config_insert" BEFORE INSERT ON "global_config" WHEN NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_global_config_update" BEFORE UPDATE ON "global_config" WHEN NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_mail_outbox_insert" BEFORE INSERT ON "mail_outbox" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_mail_outbox_update" BEFORE UPDATE ON "mail_outbox" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_media_insert" BEFORE INSERT ON "media" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_media_update" BEFORE UPDATE ON "media" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_modules_insert" BEFORE INSERT ON "modules" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_modules_update" BEFORE UPDATE ON "modules" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_notifications_insert" BEFORE INSERT ON "notifications" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_notifications_update" BEFORE UPDATE ON "notifications" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_sessions_insert" BEFORE INSERT ON "sessions" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."last_seen" IS NULL OR NEW."last_seen"='' OR (typeof(NEW."last_seen")='text' AND length(NEW."last_seen")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."last_seen",'+0 seconds') IS NEW."last_seen")) OR NOT (NEW."expires_at" IS NULL OR NEW."expires_at"='' OR (typeof(NEW."expires_at")='text' AND length(NEW."expires_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."expires_at",'+0 seconds') IS NEW."expires_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_sessions_update" BEFORE UPDATE ON "sessions" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."last_seen" IS NULL OR NEW."last_seen"='' OR (typeof(NEW."last_seen")='text' AND length(NEW."last_seen")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."last_seen",'+0 seconds') IS NEW."last_seen")) OR NOT (NEW."expires_at" IS NULL OR NEW."expires_at"='' OR (typeof(NEW."expires_at")='text' AND length(NEW."expires_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."expires_at",'+0 seconds') IS NEW."expires_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_user_tokens_insert" BEFORE INSERT ON "user_tokens" WHEN NOT (NEW."expires_at" IS NULL OR NEW."expires_at"='' OR (typeof(NEW."expires_at")='text' AND length(NEW."expires_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."expires_at",'+0 seconds') IS NEW."expires_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_user_tokens_update" BEFORE UPDATE ON "user_tokens" WHEN NOT (NEW."expires_at" IS NULL OR NEW."expires_at"='' OR (typeof(NEW."expires_at")='text' AND length(NEW."expires_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."expires_at",'+0 seconds') IS NEW."expires_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_users_insert" BEFORE INSERT ON "users" WHEN NOT (NEW."verified_at" IS NULL OR NEW."verified_at"='' OR (typeof(NEW."verified_at")='text' AND length(NEW."verified_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."verified_at",'+0 seconds') IS NEW."verified_at")) OR NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) OR NOT (NEW."password_reset_expires" IS NULL OR NEW."password_reset_expires"='' OR (typeof(NEW."password_reset_expires")='text' AND length(NEW."password_reset_expires")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."password_reset_expires",'+0 seconds') IS NEW."password_reset_expires")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_users_update" BEFORE UPDATE ON "users" WHEN NOT (NEW."verified_at" IS NULL OR NEW."verified_at"='' OR (typeof(NEW."verified_at")='text' AND length(NEW."verified_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."verified_at",'+0 seconds') IS NEW."verified_at")) OR NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) OR NOT (NEW."password_reset_expires" IS NULL OR NEW."password_reset_expires"='' OR (typeof(NEW."password_reset_expires")='text' AND length(NEW."password_reset_expires")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."password_reset_expires",'+0 seconds') IS NEW."password_reset_expires")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_web_sessions_insert" BEFORE INSERT ON "web_sessions" WHEN NOT (NEW."expires_at" IS NULL OR NEW."expires_at"='' OR (typeof(NEW."expires_at")='text' AND length(NEW."expires_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."expires_at",'+0 seconds') IS NEW."expires_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_web_sessions_update" BEFORE UPDATE ON "web_sessions" WHEN NOT (NEW."expires_at" IS NULL OR NEW."expires_at"='' OR (typeof(NEW."expires_at")='text' AND length(NEW."expires_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."expires_at",'+0 seconds') IS NEW."expires_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER public_ids_no_delete BEFORE DELETE ON public_ids BEGIN
		SELECT RAISE(ABORT,'public ID reservations are permanent');
	END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER public_ids_no_replace BEFORE INSERT ON public_ids
	WHEN EXISTS(SELECT 1 FROM public_ids WHERE
		(namespace=NEW.namespace AND (record_id=NEW.record_id OR public_id=NEW.public_id)) OR
		(namespace IN ('publications','historical_documents') AND NEW.namespace IN ('publications','historical_documents') AND public_id=NEW.public_id)) BEGIN
		SELECT RAISE(IGNORE);
	END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER public_ids_immutable BEFORE UPDATE ON public_ids
	WHEN NEW.namespace IS NOT OLD.namespace OR NEW.record_id IS NOT OLD.record_id OR NEW.public_id IS NOT OLD.public_id OR NEW.retired < OLD.retired BEGIN
		SELECT RAISE(ABORT,'public ID mappings are immutable');
	END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_discussion_posts" AFTER DELETE ON "discussion_posts" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='posts' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_discussion_comments" AFTER DELETE ON "discussion_comments" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='comments' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_calendar_events" AFTER DELETE ON "calendar_events" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='events' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_events" AFTER DELETE ON "events" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='albums' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_media" AFTER DELETE ON "media" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='media' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_modules" AFTER DELETE ON "modules" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='modules' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_archive_requests" AFTER DELETE ON "archive_requests" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='submissions' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_users" AFTER DELETE ON "users" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='users' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_responsibilities" AFTER DELETE ON "functions" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='roles' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_meeting_publications" AFTER DELETE ON "meeting_publications" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='publications' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_historical_meeting_documents" AFTER DELETE ON "historical_meeting_documents" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='historical_documents' AND record_id=CAST(OLD."file" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER public_id_sequences_no_delete BEFORE DELETE ON public_id_sequences BEGIN
		SELECT RAISE(ABORT,'integer sequence reservations are permanent');
	END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER public_id_sequences_no_replace BEFORE INSERT ON public_id_sequences
	WHEN EXISTS(SELECT 1 FROM public_id_sequences WHERE namespace=NEW.namespace) BEGIN
		SELECT RAISE(IGNORE);
	END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER public_id_sequences_monotonic BEFORE UPDATE ON public_id_sequences
	WHEN NEW.namespace IS NOT OLD.namespace OR NEW.last_id<OLD.last_id BEGIN
		SELECT RAISE(ABORT,'integer sequences cannot decrease');
	END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_discussion_posts" AFTER INSERT ON "discussion_posts" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='posts' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_sequence_discussion_posts" AFTER INSERT ON "discussion_posts" BEGIN UPDATE public_id_sequences SET last_id=max(last_id,NEW."id") WHERE namespace='posts'; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_discussion_comments" AFTER INSERT ON "discussion_comments" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='comments' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_sequence_discussion_comments" AFTER INSERT ON "discussion_comments" BEGIN UPDATE public_id_sequences SET last_id=max(last_id,NEW."id") WHERE namespace='comments'; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_calendar_events" AFTER INSERT ON "calendar_events" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='events' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_sequence_calendar_events" AFTER INSERT ON "calendar_events" BEGIN UPDATE public_id_sequences SET last_id=max(last_id,NEW."id") WHERE namespace='events'; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_events" AFTER INSERT ON "events" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='albums' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_sequence_events" AFTER INSERT ON "events" BEGIN UPDATE public_id_sequences SET last_id=max(last_id,NEW."id") WHERE namespace='albums'; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_media" AFTER INSERT ON "media" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='media' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_sequence_media" AFTER INSERT ON "media" BEGIN UPDATE public_id_sequences SET last_id=max(last_id,NEW."id") WHERE namespace='media'; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_modules" AFTER INSERT ON "modules" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='modules' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_sequence_modules" AFTER INSERT ON "modules" BEGIN UPDATE public_id_sequences SET last_id=max(last_id,NEW."id") WHERE namespace='modules'; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_archive_requests" AFTER INSERT ON "archive_requests" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='submissions' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_users" AFTER INSERT ON "users" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='users' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_sequence_users" AFTER INSERT ON "users" BEGIN UPDATE public_id_sequences SET last_id=max(last_id,NEW."id") WHERE namespace='users'; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_responsibilities" AFTER INSERT ON "functions" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='roles' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_meeting_publications" AFTER INSERT ON "meeting_publications" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='publications' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_historical_meeting_documents" AFTER INSERT ON "historical_meeting_documents" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='historical_documents' AND record_id=CAST(NEW."file" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_programs_updated_at AFTER UPDATE ON programs BEGIN
    UPDATE programs SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_programs" AFTER INSERT ON "programs" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='programs' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_programs" AFTER DELETE ON "programs" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='programs' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_sequence_programs" AFTER INSERT ON "programs" BEGIN UPDATE public_id_sequences SET last_id=max(last_id,NEW."id") WHERE namespace='programs'; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_programs_insert" BEFORE INSERT ON "programs" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_programs_update" BEFORE UPDATE ON "programs" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_sequence_study_programs AFTER INSERT ON study_programs BEGIN
		UPDATE public_id_sequences SET last_id=max(last_id,NEW.id) WHERE namespace='study_programs';
	END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_study_programs AFTER INSERT ON study_programs
	WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='study_programs' AND record_id=CAST(NEW.id AS TEXT)) BEGIN
		SELECT RAISE(ABORT,'resource record identity is permanently reserved');
	END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_study_programs AFTER DELETE ON study_programs BEGIN
		UPDATE public_ids SET retired=1 WHERE namespace='study_programs' AND record_id=CAST(OLD.id AS TEXT);
	END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_archive_updated_at AFTER UPDATE ON archive BEGIN
    UPDATE archive SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_archive_validate_version
BEFORE INSERT ON archive
FOR EACH ROW
BEGIN
    SELECT CASE
        WHEN (SELECT COUNT(*) FROM program_versions pv 
              JOIN modules m ON m.program_id = pv.program_id 
              WHERE m.id = NEW.module_id AND pv.name = NEW.version) = 0
        THEN RAISE(ABORT, 'Invalid version for the program associated with this module')
    END;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_no_reuse_archive" AFTER INSERT ON "archive" WHEN EXISTS(SELECT 1 FROM public_ids WHERE namespace='documents' AND record_id=CAST(NEW."id" AS TEXT)) BEGIN SELECT RAISE(ABORT,'resource record identity is permanently reserved'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_retire_archive" AFTER DELETE ON "archive" BEGIN UPDATE public_ids SET retired=1 WHERE namespace='documents' AND record_id=CAST(OLD."id" AS TEXT); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_public_ids_sequence_archive" AFTER INSERT ON "archive" BEGIN UPDATE public_id_sequences SET last_id=max(last_id,NEW."id") WHERE namespace='documents'; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_archive_insert" BEFORE INSERT ON "archive" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER "trg_utc_archive_update" BEFORE UPDATE ON "archive" WHEN NOT (NEW."created_at" IS NULL OR NEW."created_at"='' OR (typeof(NEW."created_at")='text' AND length(NEW."created_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."created_at",'+0 seconds') IS NEW."created_at")) OR NOT (NEW."updated_at" IS NULL OR NEW."updated_at"='' OR (typeof(NEW."updated_at")='text' AND length(NEW."updated_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."updated_at",'+0 seconds') IS NEW."updated_at")) OR NOT (NEW."deleted_at" IS NULL OR NEW."deleted_at"='' OR (typeof(NEW."deleted_at")='text' AND length(NEW."deleted_at")=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW."deleted_at",'+0 seconds') IS NEW."deleted_at")) BEGIN SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_utc_audit_events_insert BEFORE INSERT ON audit_events
WHEN NOT (typeof(NEW.occurred_at)='text' AND length(NEW.occurred_at)=20
    AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW.occurred_at,'+0 seconds') IS NEW.occurred_at)
BEGIN
    SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_utc_audit_events_update BEFORE UPDATE ON audit_events
WHEN NOT (typeof(NEW.occurred_at)='text' AND length(NEW.occurred_at)=20
    AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW.occurred_at,'+0 seconds') IS NEW.occurred_at)
BEGIN
    SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z; calendar dates must be YYYY-MM-DD');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_utc_regulation_documents_insert BEFORE INSERT ON regulation_documents
WHEN NOT (typeof(NEW.imported_at)='text' AND length(NEW.imported_at)=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW.imported_at,'+0 seconds') IS NEW.imported_at)
BEGIN SELECT RAISE(ABORT,'non-canonical UTC timestamp'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_utc_regulation_documents_update BEFORE UPDATE ON regulation_documents
WHEN NOT (typeof(NEW.imported_at)='text' AND length(NEW.imported_at)=20 AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW.imported_at,'+0 seconds') IS NEW.imported_at)
BEGIN SELECT RAISE(ABORT,'non-canonical UTC timestamp'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER users_email_insert BEFORE INSERT ON users
		WHEN NEW.email<>lower(trim(NEW.email)) BEGIN SELECT RAISE(ABORT,'email must be lowercase and trimmed'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER users_email_update BEFORE UPDATE OF email ON users
		WHEN NEW.email<>lower(trim(NEW.email)) BEGIN SELECT RAISE(ABORT,'email must be lowercase and trimmed'); END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_legal_account_revision AFTER UPDATE OF name,public_name ON users
		WHEN (OLD.name IS NOT NEW.name OR OLD.public_name IS NOT NEW.public_name) AND EXISTS (
			SELECT 1 FROM user_functions uf JOIN organization o ON uf.function_id=json_extract(o.data,'$.ChairResponsibility') WHERE uf.user_id=NEW.id
		) BEGIN UPDATE organization SET data=json_set(data,'$.LegalUpdated',strftime('%Y-%m-%d','now')) WHERE id=1; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_legal_assignment_added AFTER INSERT ON user_functions
		WHEN NEW.function_id=(SELECT json_extract(data,'$.ChairResponsibility') FROM organization WHERE id=1)
		BEGIN UPDATE organization SET data=json_set(data,'$.LegalUpdated',strftime('%Y-%m-%d','now')) WHERE id=1; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_legal_assignment_removed AFTER DELETE ON user_functions
		WHEN OLD.function_id=(SELECT json_extract(data,'$.ChairResponsibility') FROM organization WHERE id=1)
		BEGIN UPDATE organization SET data=json_set(data,'$.LegalUpdated',strftime('%Y-%m-%d','now')) WHERE id=1; END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_utc_legacy_reference_repairs_insert
BEFORE INSERT ON legacy_reference_repairs
WHEN NOT (typeof(NEW.recorded_at)='text' AND length(NEW.recorded_at)=20
    AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW.recorded_at,'+0 seconds') IS NEW.recorded_at)
BEGIN
    SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_utc_legacy_reference_repairs_update
BEFORE UPDATE ON legacy_reference_repairs
WHEN NOT (typeof(NEW.recorded_at)='text' AND length(NEW.recorded_at)=20
    AND strftime('%Y-%m-%dT%H:%M:%SZ',NEW.recorded_at,'+0 seconds') IS NEW.recorded_at)
BEGIN
    SELECT RAISE(ABORT,'timestamps must be UTC RFC 3339 ending in Z');
END;
-- +goose StatementEnd

INSERT INTO organizations (id, name) VALUES (1, 'Fachschaft Informatik');

INSERT INTO public_id_sequences (namespace, last_id) VALUES ('posts', 0);

INSERT INTO public_id_sequences (namespace, last_id) VALUES ('comments', 0);

INSERT INTO public_id_sequences (namespace, last_id) VALUES ('events', 0);

INSERT INTO public_id_sequences (namespace, last_id) VALUES ('albums', 0);

INSERT INTO public_id_sequences (namespace, last_id) VALUES ('media', 0);

INSERT INTO public_id_sequences (namespace, last_id) VALUES ('modules', 0);

INSERT INTO public_id_sequences (namespace, last_id) VALUES ('programs', 0);

INSERT INTO public_id_sequences (namespace, last_id) VALUES ('documents', 0);

INSERT INTO public_id_sequences (namespace, last_id) VALUES ('users', 0);

INSERT INTO public_id_sequences (namespace, last_id) VALUES ('study_programs', 0);

INSERT INTO ref_user_roles (role) VALUES ('admin'), ('editor'), ('user');
INSERT INTO ref_discussion_types (type) VALUES ('discussion'), ('news'), ('event');
INSERT INTO ref_notification_types (type) VALUES ('archive'), ('discussion'), ('news');
INSERT INTO ref_activity_types (type) VALUES
    ('POST_CREATED'), ('COMMENT_ADDED'), ('EXAM_UPLOADED'),
    ('USER_REGISTERED'), ('PROFILE_UPDATED');
