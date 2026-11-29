-- name: ListPrograms :many
SELECT id, name, degree
FROM programs
WHERE deleted_at IS NULL
ORDER BY name COLLATE NOCASE, degree, id;

-- name: GetProgram :one
SELECT id, name, degree
FROM programs
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: CreateProgram :one
INSERT INTO programs (id, name, degree)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(degree))
RETURNING id, name, degree;

-- name: UpdateProgram :execrows
UPDATE programs
SET name = sqlc.arg(name), degree = sqlc.arg(degree)
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: DeleteProgram :execrows
UPDATE programs
SET deleted_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: ListRegulations :many
SELECT r.id, r.program_id, p.name AS program_name, p.degree, r.year, r.po_url, r.handbook_url, r.active
FROM regulations AS r
JOIN programs AS p ON p.id = r.program_id AND p.deleted_at IS NULL
ORDER BY p.name COLLATE NOCASE, p.degree, r.year DESC, r.id;

-- name: GetRegulation :one
SELECT r.id, r.program_id, p.name AS program_name, p.degree, r.year, r.po_url, r.handbook_url, r.active
FROM regulations AS r
JOIN programs AS p ON p.id = r.program_id AND p.deleted_at IS NULL
WHERE r.id = sqlc.arg(id);

-- name: CreateRegulation :one
INSERT INTO regulations (id, program_id, year, po_url, handbook_url, active)
VALUES (sqlc.arg(id), sqlc.arg(program_id), sqlc.arg(year), sqlc.arg(po_url), sqlc.arg(handbook_url), sqlc.arg(active))
RETURNING id, program_id, year, po_url, handbook_url, active;

-- name: UpdateRegulation :execrows
UPDATE regulations
SET program_id = sqlc.arg(program_id), year = sqlc.arg(year), po_url = sqlc.arg(po_url),
    handbook_url = sqlc.arg(handbook_url), active = sqlc.arg(active)
WHERE id = sqlc.arg(id);

-- name: DeleteRegulation :execrows
DELETE FROM regulations WHERE id = sqlc.arg(id);

-- name: ListModules :many
SELECT id, name, alias
FROM modules
WHERE deleted_at IS NULL
ORDER BY name COLLATE NOCASE, id;

-- name: GetModule :one
SELECT id, name, alias
FROM modules
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: CreateModule :one
INSERT INTO modules (id, name, alias)
VALUES (sqlc.arg(id), sqlc.arg(name), sqlc.arg(alias))
RETURNING id, name, alias;

-- name: UpdateModule :execrows
UPDATE modules
SET name = sqlc.arg(name), alias = sqlc.arg(alias)
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: DeleteModule :execrows
UPDATE modules
SET deleted_at = strftime('%Y-%m-%dT%H:%M:%SZ', 'now')
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: ListModuleRegulations :many
SELECT regulation_id
FROM regulation_modules
WHERE module_id = sqlc.arg(module_id)
ORDER BY regulation_id;

-- name: ListAllRegulationModules :many
SELECT rm.module_id, rm.regulation_id, r.program_id, p.name AS program_name, p.degree, r.year
FROM regulation_modules AS rm
JOIN regulations AS r ON r.id = rm.regulation_id
JOIN programs AS p ON p.id = r.program_id AND p.deleted_at IS NULL
ORDER BY rm.module_id, p.name COLLATE NOCASE, p.degree, r.year DESC;

-- name: ClearModuleRegulations :exec
DELETE FROM regulation_modules WHERE module_id = sqlc.arg(module_id);

-- name: AddModuleRegulation :exec
INSERT OR IGNORE INTO regulation_modules (regulation_id, module_id)
VALUES (sqlc.arg(regulation_id), sqlc.arg(module_id));
