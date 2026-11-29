-- name: ExamStudyPrograms :many
SELECT sp.id,sp.name,COALESCE(pq.degree,'') AS degree,COUNT(m.id) AS module_count
FROM study_programs sp
LEFT JOIN program_qualifications pq ON pq.study_program_id=sp.id
 AND EXISTS(SELECT 1 FROM programs p WHERE p.id=pq.legacy_program_id AND p.deleted_at IS NULL)
LEFT JOIN modules m ON m.program_id=pq.legacy_program_id AND m.deleted_at IS NULL
GROUP BY sp.id,sp.name,pq.degree ORDER BY sp.name COLLATE NOCASE,sp.id,pq.degree;

-- name: ExamRegulations :many
SELECT pv.program_id,COALESCE(sp.name,p.name) AS program,COALESCE(pq.degree,'') AS degree,pv.name AS version
FROM program_versions pv JOIN programs p ON p.id=pv.program_id AND p.deleted_at IS NULL
LEFT JOIN program_qualifications pq ON pq.legacy_program_id=p.id
LEFT JOIN study_programs sp ON sp.id=pq.study_program_id
ORDER BY pv.name DESC,COALESCE(sp.name,p.name) COLLATE NOCASE,pq.degree,p.id;

-- name: ExamRegulationSnapshot :one
SELECT blob_key,sha256,nbytes FROM regulation_documents WHERE source_url=sqlc.arg(source_url);

-- name: ExamInsertRegulationDocument :exec
INSERT INTO regulation_documents(id,source_url,filename,blob_key,sha256,nbytes)
VALUES(sqlc.arg(id),sqlc.arg(source_url),sqlc.arg(filename),sqlc.arg(blob_key),sqlc.arg(sha256),sqlc.arg(nbytes));

-- name: ExamRegulationDocument :one
SELECT blob_key,filename FROM regulation_documents WHERE id=sqlc.arg(id);

-- name: ExamRegulationLinks :many
SELECT source_url,id FROM regulation_documents;
