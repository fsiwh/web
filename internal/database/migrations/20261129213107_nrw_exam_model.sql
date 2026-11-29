-- +goose NO TRANSACTION
-- +goose Up

PRAGMA foreign_keys = OFF;

BEGIN IMMEDIATE;

DROP VIEW IF EXISTS archive_placements;
DROP TRIGGER IF EXISTS trg_archive_validate_version;
DROP TRIGGER IF EXISTS trg_exams_validate_version;
DROP TRIGGER IF EXISTS trg_programs_updated_at;
DROP TRIGGER IF EXISTS trg_modules_updated_at;
DROP TRIGGER IF EXISTS trg_public_ids_no_reuse_study_programs;
DROP TRIGGER IF EXISTS trg_public_ids_retire_study_programs;
DROP TRIGGER IF EXISTS trg_public_ids_seq_study_programs;
DROP TRIGGER IF EXISTS trg_public_ids_sequence_study_programs;
DROP TRIGGER IF EXISTS trg_public_ids_no_reuse_programs;
DROP TRIGGER IF EXISTS trg_public_ids_retire_programs;
DROP TRIGGER IF EXISTS trg_public_ids_seq_programs;
DROP TRIGGER IF EXISTS trg_public_ids_sequence_programs;
DROP TRIGGER IF EXISTS trg_public_ids_no_reuse_modules;
DROP TRIGGER IF EXISTS trg_public_ids_retire_modules;
DROP TRIGGER IF EXISTS trg_public_ids_seq_modules;
DROP TRIGGER IF EXISTS trg_public_ids_sequence_modules;

CREATE TABLE programs_new (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL,
    degree     TEXT    NOT NULL DEFAULT '' CHECK (degree IN ('Bachelor', 'Master', '')),
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT,
    UNIQUE (name, degree)
) STRICT;

INSERT INTO programs_new (id, name, degree, created_at, updated_at, deleted_at)
SELECT p.id,
       COALESCE(sp.name, trim(replace(replace(replace(replace(p.name, ' (B. Sc.)', ''), ' (M. Sc.)', ''), ' (B.Sc.)', ''), ' (M.Sc.)', ''))),
       COALESCE(pq.degree, CASE WHEN p.name LIKE '%(B.%' THEN 'Bachelor' WHEN p.name LIKE '%(M.%' THEN 'Master' ELSE '' END),
       p.created_at,
       p.updated_at,
       p.deleted_at
FROM programs AS p
LEFT JOIN program_qualifications AS pq ON pq.legacy_program_id = p.id
LEFT JOIN study_programs AS sp ON sp.id = pq.study_program_id;

CREATE TABLE regulations (
    id           INTEGER PRIMARY KEY,
    program_id   INTEGER NOT NULL REFERENCES programs(id) ON DELETE RESTRICT,
    year         TEXT    NOT NULL CHECK (length(year) = 4 AND year GLOB '[0-9][0-9][0-9][0-9]'),
    po_url       TEXT    NOT NULL DEFAULT '',
    handbook_url TEXT    NOT NULL DEFAULT '',
    active       INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
    UNIQUE (program_id, year)
) STRICT;

INSERT INTO regulations (program_id, year)
SELECT program_id, name
FROM versions
ORDER BY program_id, name;

CREATE TABLE modules_new (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE,
    alias      TEXT    NOT NULL DEFAULT '',
    created_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at TEXT    NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    deleted_at TEXT
) STRICT;

INSERT INTO modules_new (id, name, alias, created_at, updated_at, deleted_at)
SELECT MIN(id),
       name,
       COALESCE(MAX(NULLIF(alias, '')), ''),
       MIN(created_at),
       MAX(updated_at),
       CASE WHEN SUM(CASE WHEN deleted_at IS NULL THEN 1 ELSE 0 END) > 0 THEN NULL ELSE MAX(deleted_at) END
FROM modules
GROUP BY name;

CREATE TABLE regulation_modules (
    regulation_id INTEGER NOT NULL REFERENCES regulations(id) ON DELETE CASCADE,
    module_id     INTEGER NOT NULL REFERENCES modules(id) ON DELETE RESTRICT,
    PRIMARY KEY (regulation_id, module_id)
) STRICT;

INSERT OR IGNORE INTO regulation_modules (regulation_id, module_id)
SELECT r.id, mn.id
FROM modules AS m
JOIN modules_new AS mn ON mn.name = m.name
JOIN regulations AS r ON r.program_id = m.program_id;

INSERT OR IGNORE INTO regulation_modules (regulation_id, module_id)
SELECT r.id, mn.id
FROM exam_modules AS em
JOIN modules AS m ON m.id = em.module_id
JOIN modules_new AS mn ON mn.name = m.name
JOIN regulations AS r ON r.program_id = m.program_id AND r.year = em.version;

UPDATE exams
SET module_id = (
    SELECT mn.id
    FROM modules AS m
    JOIN modules_new AS mn ON mn.name = m.name
    WHERE m.id = exams.module_id
)
WHERE EXISTS (SELECT 1 FROM modules AS m WHERE m.id = exams.module_id);

DROP TABLE exam_modules;
DROP TABLE versions;
DROP TABLE program_qualifications;
DROP TABLE study_programs;
DROP TABLE modules;
DROP TABLE programs;

ALTER TABLE programs_new RENAME TO programs;
ALTER TABLE modules_new RENAME TO modules;

CREATE INDEX ix_programs_name ON programs(name);
CREATE INDEX ix_programs_active ON programs(deleted_at) WHERE deleted_at IS NULL;
CREATE INDEX ix_modules_active ON modules(deleted_at) WHERE deleted_at IS NULL;
CREATE INDEX ix_regulations_program ON regulations(program_id);
CREATE INDEX ix_regulation_modules_module ON regulation_modules(module_id);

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
CREATE TRIGGER trg_exams_validate_version BEFORE INSERT ON exams
WHEN NOT EXISTS (
    SELECT 1
    FROM regulation_modules AS rm
    JOIN regulations AS r ON r.id = rm.regulation_id
    WHERE rm.module_id = NEW.module_id AND r.year = NEW.version
)
BEGIN
    SELECT RAISE(ABORT, 'exam version does not match module regulation');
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
CREATE TRIGGER trg_public_ids_no_reuse_regulations AFTER INSERT ON regulations
WHEN EXISTS (SELECT 1 FROM public_ids WHERE namespace = 'regulations' AND record_id = CAST(NEW.id AS TEXT))
BEGIN
    SELECT RAISE(ABORT, 'resource record identity is permanently reserved');
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_retire_regulations AFTER DELETE ON regulations
BEGIN
    UPDATE public_ids SET retired = 1 WHERE namespace = 'regulations' AND record_id = CAST(OLD.id AS TEXT);
END;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE TRIGGER trg_public_ids_seq_regulations AFTER INSERT ON regulations
BEGIN
    UPDATE public_id_sequences SET last_id = max(last_id, NEW.id) WHERE namespace = 'regulations';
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

INSERT OR IGNORE INTO public_id_sequences (namespace, last_id)
VALUES ('regulations', COALESCE((SELECT MAX(id) FROM regulations), 0));

UPDATE public_ids SET retired = 1 WHERE namespace = 'study_programs';

COMMIT;

PRAGMA foreign_keys = ON;

-- +goose Down
SELECT 1;
