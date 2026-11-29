-- name: ExamModuleTitle :one
SELECT m.name FROM modules m JOIN programs p ON p.id=m.program_id AND p.deleted_at IS NULL
WHERE m.id=sqlc.arg(id) AND m.deleted_at IS NULL;

-- name: ExamCatalogPrograms :many
SELECT DISTINCT m.program_id FROM modules m JOIN programs p ON p.id=m.program_id AND p.deleted_at IS NULL
WHERE m.deleted_at IS NULL;

-- name: ExamCatalogVersions :many
SELECT pv.name FROM program_versions pv JOIN programs p ON p.id=pv.program_id AND p.deleted_at IS NULL
UNION SELECT version FROM archive_placements;

-- name: ListPublishedExamVersions :many
SELECT DISTINCT b.version
FROM archive a JOIN archive_placements b ON b.archive_id = a.id
JOIN modules m ON m.id = b.module_id AND m.deleted_at IS NULL
JOIN programs p ON p.id = m.program_id AND p.deleted_at IS NULL
WHERE a.is_latest = 1 AND a.deleted_at IS NULL AND a.mime_type = 'application/pdf'
  AND NOT EXISTS (SELECT 1 FROM archive_entry_aliases x WHERE x.legacy_id = a.id AND x.canonical_id != a.id)
  AND (a.request_id IS NULL OR EXISTS (SELECT 1 FROM archive_requests r WHERE r.id = a.request_id AND r.status = 'approved'));

-- name: ExamCatalogPage :many
WITH entries AS (
 SELECT a.id,b.module_id,p.id AS program_id,b.version,a.exam_date,a.comment,a.nbytes,m.name AS title,m.alias,
        COALESCE(sp.name,p.name) AS program_name,COALESCE(pq.degree,'') AS explicit_degree,
        CAST((SELECT original.user_id FROM archive original WHERE original.group_id=a.group_id ORDER BY original.edit_version,original.id LIMIT 1) AS INTEGER) AS owner_id
 FROM archive a JOIN archive_placements b ON b.archive_id=a.id
 JOIN modules m ON m.id=b.module_id AND m.deleted_at IS NULL
 JOIN programs p ON p.id=m.program_id AND p.deleted_at IS NULL
 LEFT JOIN program_qualifications pq ON pq.legacy_program_id=p.id
 LEFT JOIN study_programs sp ON sp.id=pq.study_program_id
 WHERE a.is_latest=1 AND a.deleted_at IS NULL AND a.mime_type='application/pdf'
 AND NOT EXISTS(SELECT 1 FROM archive_entry_aliases x WHERE x.legacy_id=a.id AND x.canonical_id!=a.id)
 AND (a.request_id IS NULL OR EXISTS(SELECT 1 FROM archive_requests r WHERE r.id=a.request_id AND r.status='approved'))
), normalized AS (
 SELECT *, CAST(CASE WHEN CAST(sqlc.arg(by_document) AS INTEGER) THEN CAST(id AS TEXT) ELSE title END AS TEXT) AS group_key,
        CAST(CASE WHEN explicit_degree!='' THEN lower(explicit_degree)
                  WHEN substr(program_name,-9)=' (B. Sc.)' OR substr(program_name,-8)=' (B.Sc.)' THEN 'bachelor'
                  WHEN substr(program_name,-9)=' (M. Sc.)' OR substr(program_name,-8)=' (M.Sc.)' THEN 'master'
                  ELSE '' END AS TEXT) AS degree
 FROM entries
), matching AS (
 SELECT * FROM normalized
 WHERE (NOT CAST(sqlc.arg(by_document) AS INTEGER) OR title=CAST(sqlc.arg(module_title) AS TEXT))
 AND (CAST(sqlc.arg(program_ids) AS TEXT)='[]' OR program_id IN (SELECT CAST(value AS INTEGER) FROM json_each(CAST(sqlc.arg(program_ids) AS TEXT))))
 AND (CAST(sqlc.arg(degrees) AS TEXT)='[]' OR degree IN (SELECT value FROM json_each(CAST(sqlc.arg(degrees) AS TEXT))))
 AND (CAST(sqlc.arg(versions) AS TEXT)='[]' OR version IN (SELECT value FROM json_each(CAST(sqlc.arg(versions) AS TEXT))))
 AND (CAST(sqlc.arg(search) AS TEXT)='' OR instr(lower(title||' '||COALESCE(comment,'')||' '||COALESCE(alias,'')),CAST(sqlc.arg(search) AS TEXT))>0)
), ranked AS (
 SELECT group_key,
        CAST(row_number() OVER (ORDER BY MAX(exam_date) DESC,MAX(id) DESC,group_key) AS INTEGER) AS position,
        CAST(count(*) OVER () AS INTEGER) AS total
 FROM matching GROUP BY group_key
), selected AS (
 SELECT *, min(CAST(sqlc.arg(page) AS INTEGER)-1,(total-1)/CAST(sqlc.arg(page_size) AS INTEGER))*CAST(sqlc.arg(page_size) AS INTEGER) AS page_start
 FROM ranked
)
SELECT m.id,m.module_id,m.program_id,m.version,m.exam_date,m.comment,m.nbytes,m.title,m.alias,
       m.program_name,m.explicit_degree,m.degree,m.owner_id,s.total
FROM matching m JOIN selected s ON s.group_key=m.group_key
WHERE s.position>s.page_start AND s.position<=s.page_start+CAST(sqlc.arg(page_size) AS INTEGER)
ORDER BY s.position,m.exam_date DESC,m.id DESC,m.module_id;

-- name: ExamQualifications :many
SELECT p.id,p.name,pq.study_program_id,COALESCE(sp.name,p.name) AS label,COALESCE(pq.degree,'') AS degree
FROM programs p LEFT JOIN program_qualifications pq ON pq.legacy_program_id=p.id
LEFT JOIN study_programs sp ON sp.id=pq.study_program_id WHERE p.deleted_at IS NULL;

-- name: ExamStudyProgramID :one
SELECT study_program_id FROM program_qualifications WHERE legacy_program_id=sqlc.arg(legacy_id);
