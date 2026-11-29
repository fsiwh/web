-- name: ExamModuleTitle :one
SELECT m.name
FROM modules AS m
WHERE m.id = sqlc.arg(id) AND m.deleted_at IS NULL;

-- name: ExamCatalogOptions :many
SELECT m.id AS module_id, m.name AS module_name, p.id AS program_id, p.name AS program_name,
       p.degree, r.year
FROM regulation_modules AS rm
JOIN modules AS m ON m.id = rm.module_id AND m.deleted_at IS NULL
JOIN regulations AS r ON r.id = rm.regulation_id
JOIN programs AS p ON p.id = r.program_id AND p.deleted_at IS NULL
ORDER BY m.name COLLATE NOCASE, p.name COLLATE NOCASE, p.degree, r.year DESC;

-- name: ExamCatalogPage :many
WITH entries AS (
    SELECT e.id, e.module_id, p.id AS program_id, r.year AS version, e.exam_date, e.comment, e.nbytes,
           m.name AS title, m.alias, p.name AS program_name, lower(p.degree) AS degree,
           CAST((SELECT o.user_id FROM exams AS o WHERE o.group_id = e.group_id ORDER BY o.edit_version, o.id LIMIT 1) AS INTEGER) AS owner_id
    FROM exams AS e
    JOIN modules AS m ON m.id = e.module_id AND m.deleted_at IS NULL
    JOIN regulation_modules AS rm ON rm.module_id = m.id
    JOIN regulations AS r ON r.id = rm.regulation_id AND r.year = e.version
    JOIN programs AS p ON p.id = r.program_id AND p.deleted_at IS NULL
    WHERE e.is_latest = 1 AND e.deleted_at IS NULL AND e.mime_type = 'application/pdf'
      AND (e.request_id IS NULL OR EXISTS (SELECT 1 FROM submissions AS s WHERE s.id = e.request_id AND s.status = 'approved'))
), matching AS (
    SELECT *, CAST(CASE WHEN CAST(sqlc.arg(by_document) AS INTEGER) THEN CAST(id AS TEXT) ELSE CAST(module_id AS TEXT) END AS TEXT) AS group_key
    FROM entries
    WHERE (NOT CAST(sqlc.arg(by_document) AS INTEGER) OR module_id = CAST(sqlc.arg(module_id) AS INTEGER))
      AND (CAST(sqlc.arg(program_names) AS TEXT) = '[]' OR program_name IN (SELECT value FROM json_each(CAST(sqlc.arg(program_names) AS TEXT))))
      AND (CAST(sqlc.arg(degrees) AS TEXT) = '[]' OR degree IN (SELECT value FROM json_each(CAST(sqlc.arg(degrees) AS TEXT))))
      AND (CAST(sqlc.arg(versions) AS TEXT) = '[]' OR version IN (SELECT value FROM json_each(CAST(sqlc.arg(versions) AS TEXT))))
      AND (CAST(sqlc.arg(search) AS TEXT) = '' OR instr(lower(title || ' ' || COALESCE(comment, '') || ' ' || alias), CAST(sqlc.arg(search) AS TEXT)) > 0)
), ranked AS (
    SELECT group_key,
           CAST(row_number() OVER (ORDER BY MAX(exam_date) DESC, MAX(id) DESC, group_key) AS INTEGER) AS position,
           CAST(count(*) OVER () AS INTEGER) AS total
    FROM matching
    GROUP BY group_key
), selected AS (
    SELECT *, min(CAST(sqlc.arg(page) AS INTEGER) - 1, (total - 1) / CAST(sqlc.arg(page_size) AS INTEGER)) * CAST(sqlc.arg(page_size) AS INTEGER) AS page_start
    FROM ranked
)
SELECT m.id, m.module_id, m.program_id, m.version, m.exam_date, m.comment, m.nbytes,
       m.title, m.alias, m.program_name, m.degree, m.owner_id, s.total
FROM matching AS m
JOIN selected AS s ON s.group_key = m.group_key
WHERE s.position > s.page_start AND s.position <= s.page_start + CAST(sqlc.arg(page_size) AS INTEGER)
ORDER BY s.position, m.exam_date DESC, m.id DESC, m.program_name, m.version DESC;
