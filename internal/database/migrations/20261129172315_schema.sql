-- +goose Up

CREATE TABLE ref_user_roles (
    role TEXT PRIMARY KEY
) STRICT;

CREATE TABLE ref_discussion_types (
    type TEXT PRIMARY KEY
) STRICT;

CREATE TABLE orgs (
    id   INTEGER PRIMARY KEY,
    name TEXT    NOT NULL UNIQUE
) STRICT;

CREATE TABLE settings (
    id   INTEGER PRIMARY KEY CHECK (id = 1),
    data TEXT    NOT NULL CHECK (json_valid(data))
) STRICT;

CREATE TABLE roles (
    id              TEXT    PRIMARY KEY,
    group_name      TEXT    NOT NULL CHECK (group_name IN ('board', 'departments', 'project')),
    title           TEXT    NOT NULL,
    email           TEXT    NOT NULL DEFAULT '',
    position        INTEGER NOT NULL,
    organization_id INTEGER NOT NULL DEFAULT 1 REFERENCES orgs(id) ON DELETE RESTRICT
) STRICT;

CREATE TABLE study_programs (
    id   INTEGER PRIMARY KEY,
    name TEXT    NOT NULL UNIQUE
) STRICT;

CREATE TABLE programs (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL,
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT
) STRICT;

CREATE TABLE program_qualifications (
    legacy_program_id INTEGER PRIMARY KEY REFERENCES programs(id) ON DELETE RESTRICT,
    study_program_id  INTEGER NOT NULL REFERENCES study_programs(id) ON DELETE RESTRICT,
    degree            TEXT    NOT NULL CHECK (degree IN ('Bachelor', 'Master', ''))
) STRICT;

CREATE TABLE versions (
    program_id INTEGER NOT NULL REFERENCES programs(id) ON DELETE RESTRICT,
    name       TEXT    NOT NULL CHECK (length(name) = 4 AND name GLOB '[0-9][0-9][0-9][0-9]'),
    PRIMARY KEY (program_id, name)
) STRICT;

CREATE TABLE modules (
    id         INTEGER PRIMARY KEY,
    program_id INTEGER NOT NULL REFERENCES programs(id) ON DELETE RESTRICT,
    name       TEXT    NOT NULL,
    alias      TEXT,
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT,
    UNIQUE (program_id, name)
) STRICT;

CREATE TABLE users (
    id                     INTEGER PRIMARY KEY,
    email                  TEXT    NOT NULL UNIQUE,
    name                   TEXT    NOT NULL,
    password               TEXT    NOT NULL,
    role                   TEXT    NOT NULL DEFAULT 'user' REFERENCES ref_user_roles(role),
    active                 INTEGER NOT NULL DEFAULT 0 CHECK (active IN (0, 1)),
    verified               INTEGER NOT NULL DEFAULT 0 CHECK (verified IN (0, 1)),
    verified_at            TEXT,
    verification_token     TEXT,
    program_id             INTEGER REFERENCES programs(id) ON DELETE RESTRICT,
    theme                  TEXT    NOT NULL DEFAULT 'system' CHECK (theme IN ('light', 'dark', 'system')),
    private                INTEGER NOT NULL DEFAULT 0 CHECK (private IN (0, 1)),
    avatar_url             TEXT,
    created_at             TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at             TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at             TEXT,
    password_reset_token   TEXT,
    password_reset_expires TEXT,
    public_email           TEXT    NOT NULL DEFAULT '',
    public_name            TEXT    NOT NULL DEFAULT '',
    invitation_pending     INTEGER NOT NULL DEFAULT 0 CHECK (invitation_pending IN (0, 1))
) STRICT;

CREATE TABLE sessions (
    id              TEXT    PRIMARY KEY,
    user_id         INTEGER REFERENCES users(id) ON DELETE CASCADE,
    expires_at      TEXT    NOT NULL,
    idle_expires_at TEXT,
    remembered      INTEGER NOT NULL DEFAULT 0 CHECK (remembered IN (0, 1)),
    login_role      TEXT    NOT NULL DEFAULT ''
) STRICT;

CREATE TABLE tokens (
    id         TEXT    PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    kind       TEXT    NOT NULL CHECK (kind IN ('verify', 'reset')),
    expires_at TEXT    NOT NULL,
    UNIQUE (user_id, kind)
) STRICT;

CREATE TABLE email_changes (
    user_id        INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    token_id       TEXT    NOT NULL UNIQUE REFERENCES tokens(id) ON DELETE CASCADE,
    email          TEXT    NOT NULL,
    previous_email TEXT    NOT NULL
) STRICT;

CREATE TABLE mail_subs (
    user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE
) STRICT;

CREATE TABLE members (
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    function_id TEXT    NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    position    INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (user_id, function_id)
) STRICT;

CREATE TABLE blobs (
    checksum TEXT    PRIMARY KEY,
    blob_key TEXT    NOT NULL UNIQUE,
    nbytes   INTEGER NOT NULL CHECK (nbytes >= 0)
) STRICT;

CREATE TABLE submissions (
    id           TEXT    PRIMARY KEY,
    user_id      INTEGER NOT NULL REFERENCES users(id),
    status       TEXT    NOT NULL DEFAULT 'draft' CHECK (status IN ('draft', 'pending', 'approved', 'rejected')),
    revision_of  INTEGER REFERENCES exams(id),
    created_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    submitted_at TEXT,
    reviewed_at  TEXT,
    reviewed_by  INTEGER REFERENCES users(id)
) STRICT;

CREATE TABLE exams (
    id           INTEGER PRIMARY KEY,
    group_id     INTEGER NOT NULL,
    user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    module_id    INTEGER NOT NULL REFERENCES modules(id) ON DELETE RESTRICT,
    version      TEXT    NOT NULL CHECK (length(version) = 4 AND version GLOB '[0-9][0-9][0-9][0-9]'),
    exam_date    TEXT    NOT NULL,
    comment      TEXT,
    edit_version INTEGER NOT NULL DEFAULT 1,
    is_latest    INTEGER NOT NULL DEFAULT 1 CHECK (is_latest IN (0, 1)),
    access_key   TEXT    NOT NULL UNIQUE,
    mime_type    TEXT    NOT NULL CHECK (mime_type IN ('application/pdf')),
    nbytes       INTEGER NOT NULL,
    checksum     TEXT    NOT NULL,
    created_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at   TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at   TEXT,
    request_id   TEXT    REFERENCES submissions(id)
) STRICT;

CREATE TABLE exam_modules (
    archive_id INTEGER NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    module_id  INTEGER NOT NULL REFERENCES modules(id) ON DELETE RESTRICT,
    version    TEXT    NOT NULL CHECK (length(version) = 4 AND version GLOB '[0-9][0-9][0-9][0-9]'),
    PRIMARY KEY (archive_id, module_id, version)
) STRICT;

CREATE TABLE exam_group_aliases (
    group_id           INTEGER PRIMARY KEY,
    canonical_group_id INTEGER NOT NULL
) STRICT;

CREATE TABLE exam_aliases (
    legacy_id    INTEGER PRIMARY KEY REFERENCES exams(id) ON DELETE CASCADE,
    canonical_id INTEGER NOT NULL REFERENCES exams(id) ON DELETE RESTRICT
) STRICT;

CREATE TABLE exam_prefs (
    user_id  INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    programs TEXT    NOT NULL CHECK (json_valid(programs) AND json_type(programs) = 'array'),
    degrees  TEXT    NOT NULL CHECK (json_valid(degrees) AND json_type(degrees) = 'array'),
    versions TEXT    NOT NULL CHECK (json_valid(versions) AND json_type(versions) = 'array')
) STRICT;

CREATE TABLE regulations (
    id          TEXT    PRIMARY KEY,
    source_url  TEXT    NOT NULL UNIQUE,
    filename    TEXT    NOT NULL,
    blob_key    TEXT    NOT NULL UNIQUE,
    sha256      TEXT    NOT NULL,
    nbytes      INTEGER NOT NULL CHECK (nbytes > 0),
    imported_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
) STRICT;

CREATE TABLE albums (
    id         INTEGER PRIMARY KEY,
    title      TEXT    NOT NULL,
    cover_path TEXT,
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT
) STRICT;

CREATE TABLE photos (
    id               INTEGER PRIMARY KEY,
    event_id         INTEGER NOT NULL REFERENCES albums(id) ON DELETE RESTRICT,
    user_id          INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    title            TEXT,
    description      TEXT,
    access_key       TEXT    NOT NULL UNIQUE,
    mime_type        TEXT    NOT NULL,
    nbytes           INTEGER NOT NULL,
    created_at       TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at       TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at       TEXT,
    homepage_visible INTEGER NOT NULL DEFAULT 0 CHECK (homepage_visible IN (0, 1))
) STRICT;

CREATE TABLE posts (
    id          INTEGER PRIMARY KEY,
    title       TEXT    NOT NULL,
    body        TEXT    NOT NULL,
    user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    pinned      INTEGER NOT NULL DEFAULT 0 CHECK (pinned IN (0, 1)),
    type        TEXT    NOT NULL DEFAULT 'discussion' REFERENCES ref_discussion_types(type),
    event_date  TEXT,
    location    TEXT,
    image_url   TEXT,
    created_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at  TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at  TEXT,
    body_format TEXT    NOT NULL DEFAULT 'plain' CHECK (body_format IN ('plain', 'html'))
) STRICT;

CREATE TABLE tags (
    post_id INTEGER NOT NULL REFERENCES posts(id) ON DELETE CASCADE,
    tag     TEXT    NOT NULL,
    PRIMARY KEY (post_id, tag)
) STRICT;

CREATE TABLE comments (
    id         INTEGER PRIMARY KEY,
    post_id    INTEGER NOT NULL REFERENCES posts(id) ON DELETE RESTRICT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    parent_id  INTEGER REFERENCES comments(id) ON DELETE RESTRICT,
    text       TEXT    NOT NULL,
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT
) STRICT;

CREATE TABLE post_votes (
    post_id INTEGER NOT NULL REFERENCES posts(id) ON DELETE RESTRICT,
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    vote    INTEGER NOT NULL CHECK (vote IN (1, -1)),
    PRIMARY KEY (post_id, user_id)
) STRICT;

CREATE TABLE comment_votes (
    comment_id INTEGER NOT NULL REFERENCES comments(id) ON DELETE RESTRICT,
    user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    vote       INTEGER NOT NULL CHECK (vote IN (1, -1)),
    PRIMARY KEY (comment_id, user_id)
) STRICT;

CREATE TABLE events (
    id                  INTEGER PRIMARY KEY,
    title               TEXT    NOT NULL,
    body                TEXT    NOT NULL,
    body_format         TEXT    NOT NULL DEFAULT 'plain' CHECK (body_format IN ('plain', 'html')),
    event_date          TEXT    NOT NULL DEFAULT '',
    location            TEXT    NOT NULL DEFAULT '',
    user_id             INTEGER NOT NULL REFERENCES users(id) ON DELETE RESTRICT,
    cover_key           TEXT    NOT NULL DEFAULT '',
    cover_alt           TEXT    NOT NULL DEFAULT '',
    cover_width         INTEGER NOT NULL DEFAULT 0,
    cover_height        INTEGER NOT NULL DEFAULT 0,
    legacy_post_id      INTEGER UNIQUE REFERENCES posts(id) ON DELETE RESTRICT,
    created_at          TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at          TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at          TEXT,
    source_url          TEXT    NOT NULL DEFAULT '',
    source_published_at TEXT    NOT NULL DEFAULT '',
    source_status       TEXT    NOT NULL DEFAULT '',
    gallery_album_id    INTEGER REFERENCES albums(id) ON DELETE RESTRICT,
    gallery_cover_id    INTEGER REFERENCES photos(id) ON DELETE RESTRICT
) STRICT;

CREATE TABLE meetings (
    id        TEXT    PRIMARY KEY,
    owner     TEXT    NOT NULL CHECK (length(owner) > 0),
    date      TEXT    NOT NULL,
    number    INTEGER NOT NULL,
    kind      TEXT    NOT NULL,
    filename  TEXT    NOT NULL,
    blob_key  TEXT    NOT NULL UNIQUE,
    bytes     INTEGER NOT NULL CHECK (bytes >= 0 AND bytes <= 8388608),
    sha256    TEXT    NOT NULL,
    published INTEGER NOT NULL DEFAULT 0 CHECK (published IN (0, 1))
) STRICT;

CREATE TABLE meeting_dates (
    year   INTEGER NOT NULL,
    number INTEGER NOT NULL,
    date   TEXT    NOT NULL UNIQUE,
    PRIMARY KEY (year, number)
) STRICT;

CREATE TABLE audit (
    id            INTEGER PRIMARY KEY,
    occurred_at   TEXT    NOT NULL,
    event         TEXT    NOT NULL,
    outcome       TEXT    NOT NULL,
    actor_user_id INTEGER,
    user_id       INTEGER,
    request_id    TEXT    NOT NULL DEFAULT '',
    method        TEXT    NOT NULL DEFAULT '',
    route         TEXT    NOT NULL DEFAULT '',
    details       TEXT    NOT NULL DEFAULT '{}' CHECK (json_valid(details))
) STRICT;

CREATE TABLE jobs (
    id         INTEGER PRIMARY KEY,
    kind       TEXT    NOT NULL CHECK (kind IN ('mail', 'delete_blob')),
    dedupe_key TEXT    UNIQUE,
    payload    TEXT    NOT NULL CHECK (json_valid(payload)),
    status     TEXT    NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'failed')),
    attempts   INTEGER NOT NULL DEFAULT 0,
    run_at     TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
               CHECK (run_at GLOB '????-??-??T??:??:??Z'),
    last_error TEXT    NOT NULL DEFAULT '',
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
               CHECK (created_at GLOB '????-??-??T??:??:??Z')
) STRICT;

CREATE TABLE public_ids (
    namespace TEXT    NOT NULL CHECK (length(namespace) > 0),
    record_id TEXT    NOT NULL CHECK (length(record_id) > 0),
    public_id TEXT    NOT NULL CHECK (
        length(public_id) = 11
        AND public_id NOT GLOB '*[^A-Za-z0-9_-]*'
        AND substr(public_id, 11, 1) GLOB '[AEIMQUYcgkosw048]'
    ),
    retired   INTEGER NOT NULL DEFAULT 0 CHECK (retired IN (0, 1)),
    UNIQUE (namespace, record_id),
    UNIQUE (namespace, public_id)
) STRICT;

CREATE TABLE public_id_sequences (
    namespace TEXT    PRIMARY KEY,
    last_id   INTEGER NOT NULL CHECK (last_id >= 0)
) STRICT;

CREATE UNIQUE INDEX ux_users_email_nocase ON users(email COLLATE NOCASE);
CREATE INDEX ix_users_active ON users(deleted_at) WHERE deleted_at IS NULL;
CREATE INDEX ix_sessions_user ON sessions(user_id);
CREATE INDEX ix_sessions_expiry ON sessions(expires_at);

CREATE UNIQUE INDEX ux_roles_org_group_title ON roles(organization_id, group_name, title);
CREATE INDEX ix_members_role_position ON members(function_id, position);

CREATE INDEX ix_programs_name ON programs(name);
CREATE INDEX ix_programs_active ON programs(deleted_at) WHERE deleted_at IS NULL;
CREATE INDEX ix_modules_active ON modules(deleted_at) WHERE deleted_at IS NULL;
CREATE INDEX ix_submissions_owner ON submissions(user_id, created_at);
CREATE INDEX ix_submissions_status ON submissions(status, submitted_at);
CREATE INDEX ix_exams_request ON exams(request_id);
CREATE INDEX ix_exams_group ON exams(group_id);
CREATE INDEX ix_exams_active ON exams(deleted_at) WHERE deleted_at IS NULL;

CREATE INDEX ix_albums_active ON albums(deleted_at) WHERE deleted_at IS NULL;
CREATE INDEX ix_photos_active ON photos(deleted_at) WHERE deleted_at IS NULL;
CREATE INDEX ix_photos_album_order ON photos(event_id, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;
CREATE INDEX ix_photos_homepage ON photos(created_at DESC, id DESC)
    WHERE deleted_at IS NULL AND homepage_visible = 1;

CREATE INDEX ix_posts_active ON posts(deleted_at) WHERE deleted_at IS NULL;
CREATE INDEX ix_posts_type_order ON posts(type, pinned DESC, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;
CREATE INDEX ix_posts_author_order ON posts(user_id, pinned DESC, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;
CREATE INDEX ix_comments_active ON comments(deleted_at) WHERE deleted_at IS NULL;
CREATE INDEX ix_comments_post_order ON comments(post_id, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX ux_events_source ON events(source_url) WHERE source_url != '';

CREATE INDEX ix_audit_user ON audit(user_id, occurred_at);
CREATE INDEX ix_audit_actor ON audit(actor_user_id, occurred_at);
CREATE INDEX ix_audit_event ON audit(event, occurred_at);
CREATE INDEX ix_audit_request ON audit(request_id) WHERE request_id != '';
CREATE INDEX ix_jobs_pending ON jobs(run_at, id) WHERE status = 'pending';
CREATE INDEX ix_jobs_mail ON jobs(id) WHERE kind = 'mail' AND status = 'pending';

CREATE UNIQUE INDEX ux_public_ids_document_path ON public_ids(public_id)
    WHERE namespace IN ('publications', 'historical_documents');

CREATE VIEW public_photos AS
SELECT
    p.id,
    p.event_id,
    COALESCE(p.title, '') AS title,
    COALESCE(p.description, '') AS description,
    p.access_key,
    p.mime_type,
    p.nbytes,
    p.created_at,
    p.homepage_visible,
    a.title AS album_title,
    a.created_at AS album_created_at
FROM photos AS p
JOIN albums AS a ON a.id = p.event_id
WHERE p.deleted_at IS NULL
  AND a.deleted_at IS NULL
  AND p.mime_type IN ('image/jpeg', 'image/png', 'image/gif', 'image/webp', 'image/bmp');

CREATE VIEW public_albums AS
SELECT
    a.id,
    a.title,
    COALESCE(a.cover_path, '') AS cover_path,
    a.created_at,
    (SELECT COUNT(*) FROM public_photos AS p WHERE p.event_id = a.id) AS photo_count,
    (SELECT p.id FROM public_photos AS p WHERE p.event_id = a.id
     ORDER BY p.created_at DESC, p.id DESC LIMIT 1) AS photo_id
FROM albums AS a
WHERE a.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM public_photos AS p WHERE p.event_id = a.id);

CREATE VIEW archive_placements AS
SELECT archive_id, module_id, version FROM exam_modules
UNION ALL
SELECT e.id, e.module_id, e.version FROM exams AS e
WHERE NOT EXISTS (SELECT 1 FROM exam_modules AS m WHERE m.archive_id = e.id)
  AND NOT EXISTS (SELECT 1 FROM exam_aliases AS x WHERE x.legacy_id = e.id AND x.canonical_id != e.id);

-- +goose StatementBegin
CREATE TRIGGER trg_users_updated_at AFTER UPDATE ON users
BEGIN
    UPDATE users SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_programs_updated_at AFTER UPDATE ON programs
BEGIN
    UPDATE programs SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_modules_updated_at AFTER UPDATE ON modules
BEGIN
    UPDATE modules SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_exams_updated_at AFTER UPDATE ON exams
BEGIN
    UPDATE exams SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_albums_updated_at AFTER UPDATE ON albums
BEGIN
    UPDATE albums SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_photos_updated_at AFTER UPDATE ON photos
BEGIN
    UPDATE photos SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_posts_updated_at AFTER UPDATE ON posts
BEGIN
    UPDATE posts SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_comments_updated_at AFTER UPDATE ON comments
BEGIN
    UPDATE comments SET updated_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now') WHERE id = OLD.id;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_users_email_insert BEFORE INSERT ON users
WHEN NEW.email != lower(trim(NEW.email))
BEGIN
    SELECT RAISE(ABORT, 'email must be lowercase and trimmed');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_users_email_update BEFORE UPDATE OF email ON users
WHEN NEW.email != lower(trim(NEW.email))
BEGIN
    SELECT RAISE(ABORT, 'email must be lowercase and trimmed');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_exams_validate_version BEFORE INSERT ON exams
BEGIN
    SELECT CASE
        WHEN NOT EXISTS (
            SELECT 1
            FROM versions AS v
            JOIN modules AS m ON m.program_id = v.program_id
            WHERE m.id = NEW.module_id AND v.name = NEW.version
        )
        THEN RAISE(ABORT, 'Invalid version for the program associated with this module')
    END;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_legal_responsibility_revision AFTER UPDATE OF email, group_name ON roles
WHEN (OLD.email IS NOT NEW.email OR OLD.group_name IS NOT NEW.group_name)
  AND NEW.id = (SELECT json_extract(data, '$.ChairResponsibility') FROM settings WHERE id = 1)
BEGIN
    UPDATE settings
    SET data = json_set(data, '$.LegalUpdated', strftime('%Y-%m-%d', 'now'))
    WHERE id = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_legal_account_revision AFTER UPDATE OF name, public_name ON users
WHEN (OLD.name IS NOT NEW.name OR OLD.public_name IS NOT NEW.public_name)
  AND EXISTS (
      SELECT 1
      FROM members AS m
      JOIN settings AS s ON m.function_id = json_extract(s.data, '$.ChairResponsibility')
      WHERE m.user_id = NEW.id
  )
BEGIN
    UPDATE settings
    SET data = json_set(data, '$.LegalUpdated', strftime('%Y-%m-%d', 'now'))
    WHERE id = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_legal_assignment_added AFTER INSERT ON members
WHEN NEW.function_id = (SELECT json_extract(data, '$.ChairResponsibility') FROM settings WHERE id = 1)
BEGIN
    UPDATE settings
    SET data = json_set(data, '$.LegalUpdated', strftime('%Y-%m-%d', 'now'))
    WHERE id = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_legal_assignment_removed AFTER DELETE ON members
WHEN OLD.function_id = (SELECT json_extract(data, '$.ChairResponsibility') FROM settings WHERE id = 1)
BEGIN
    UPDATE settings
    SET data = json_set(data, '$.LegalUpdated', strftime('%Y-%m-%d', 'now'))
    WHERE id = 1;
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_delete BEFORE DELETE ON public_ids
BEGIN
    SELECT RAISE(ABORT, 'public ID reservations are permanent');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_replace BEFORE INSERT ON public_ids
WHEN EXISTS (
    SELECT 1 FROM public_ids
    WHERE (namespace = NEW.namespace AND (record_id = NEW.record_id OR public_id = NEW.public_id))
       OR (namespace IN ('publications', 'historical_documents')
           AND NEW.namespace IN ('publications', 'historical_documents')
           AND public_id = NEW.public_id)
)
BEGIN
    SELECT RAISE(IGNORE);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_immutable BEFORE UPDATE ON public_ids
WHEN NEW.namespace IS NOT OLD.namespace
  OR NEW.record_id IS NOT OLD.record_id
  OR NEW.public_id IS NOT OLD.public_id
  OR NEW.retired < OLD.retired
BEGIN
    SELECT RAISE(ABORT, 'public ID mappings are immutable');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_id_sequences_no_delete BEFORE DELETE ON public_id_sequences
BEGIN
    SELECT RAISE(ABORT, 'integer sequence reservations are permanent');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_id_sequences_no_replace BEFORE INSERT ON public_id_sequences
WHEN EXISTS (SELECT 1 FROM public_id_sequences WHERE namespace = NEW.namespace)
BEGIN
    SELECT RAISE(IGNORE);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_id_sequences_monotonic BEFORE UPDATE ON public_id_sequences
WHEN NEW.namespace IS NOT OLD.namespace OR NEW.last_id < OLD.last_id
BEGIN
    SELECT RAISE(ABORT, 'integer sequences cannot decrease');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_users AFTER INSERT ON users
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'users' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_users AFTER DELETE ON users
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'users' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_seq_users AFTER INSERT ON users
BEGIN
    UPDATE public_id_sequences SET last_id = max(last_id, NEW.id) WHERE namespace = 'users';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_study_programs AFTER INSERT ON study_programs
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'study_programs' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_study_programs AFTER DELETE ON study_programs
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'study_programs' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_seq_study_programs AFTER INSERT ON study_programs
BEGIN
    UPDATE public_id_sequences SET last_id = max(last_id, NEW.id) WHERE namespace = 'study_programs';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_programs AFTER INSERT ON programs
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'programs' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_programs AFTER DELETE ON programs
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'programs' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_seq_programs AFTER INSERT ON programs
BEGIN
    UPDATE public_id_sequences SET last_id = max(last_id, NEW.id) WHERE namespace = 'programs';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_modules AFTER INSERT ON modules
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'modules' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_modules AFTER DELETE ON modules
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'modules' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_seq_modules AFTER INSERT ON modules
BEGIN
    UPDATE public_id_sequences SET last_id = max(last_id, NEW.id) WHERE namespace = 'modules';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_exams AFTER INSERT ON exams
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'documents' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_exams AFTER DELETE ON exams
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'documents' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_seq_exams AFTER INSERT ON exams
BEGIN
    UPDATE public_id_sequences SET last_id = max(last_id, NEW.id) WHERE namespace = 'documents';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_albums AFTER INSERT ON albums
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'albums' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_albums AFTER DELETE ON albums
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'albums' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_seq_albums AFTER INSERT ON albums
BEGIN
    UPDATE public_id_sequences SET last_id = max(last_id, NEW.id) WHERE namespace = 'albums';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_photos AFTER INSERT ON photos
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'media' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_photos AFTER DELETE ON photos
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'media' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_seq_photos AFTER INSERT ON photos
BEGIN
    UPDATE public_id_sequences SET last_id = max(last_id, NEW.id) WHERE namespace = 'media';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_posts AFTER INSERT ON posts
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'posts' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_posts AFTER DELETE ON posts
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'posts' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_seq_posts AFTER INSERT ON posts
BEGIN
    UPDATE public_id_sequences SET last_id = max(last_id, NEW.id) WHERE namespace = 'posts';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_comments AFTER INSERT ON comments
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'comments' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_comments AFTER DELETE ON comments
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'comments' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_seq_comments AFTER INSERT ON comments
BEGIN
    UPDATE public_id_sequences SET last_id = max(last_id, NEW.id) WHERE namespace = 'comments';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_events AFTER INSERT ON events
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'events' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_events AFTER DELETE ON events
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'events' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_seq_events AFTER INSERT ON events
BEGIN
    UPDATE public_id_sequences SET last_id = max(last_id, NEW.id) WHERE namespace = 'events';
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_submissions AFTER INSERT ON submissions
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'submissions' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_submissions AFTER DELETE ON submissions
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'submissions' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_roles AFTER INSERT ON roles
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'roles' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_roles AFTER DELETE ON roles
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'roles' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_no_reuse_meetings AFTER INSERT ON meetings
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'publications' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_meetings AFTER DELETE ON meetings
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'publications' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

INSERT INTO orgs (id, name) VALUES
    (1, 'Fachschaft Informatik');

INSERT INTO ref_user_roles (role) VALUES
    ('admin'),
    ('editor'),
    ('user');

INSERT INTO ref_discussion_types (type) VALUES
    ('discussion'),
    ('news'),
    ('event');

INSERT INTO public_id_sequences (namespace, last_id) VALUES
    ('posts', 0),
    ('comments', 0),
    ('events', 0),
    ('albums', 0),
    ('media', 0),
    ('modules', 0),
    ('programs', 0),
    ('documents', 0),
    ('users', 0),
    ('study_programs', 0);
