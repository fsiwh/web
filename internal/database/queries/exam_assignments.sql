-- name: ExamCheckPlacement :one
SELECT CAST(1 AS INTEGER) FROM modules m JOIN programs p ON p.id=m.program_id AND p.deleted_at IS NULL
JOIN program_versions v ON v.program_id=p.id AND v.name=sqlc.arg(version)
WHERE m.id=sqlc.arg(module_id) AND m.deleted_at IS NULL;

-- name: ExamAssignments :many
SELECT b.module_id,p.id AS program_id,b.version,m.name AS title,COALESCE(sp.name,p.name) AS program,COALESCE(pq.degree,'') AS degree
FROM archive_placements b JOIN modules m ON m.id=b.module_id JOIN programs p ON p.id=m.program_id
LEFT JOIN program_qualifications pq ON pq.legacy_program_id=p.id LEFT JOIN study_programs sp ON sp.id=pq.study_program_id
WHERE b.archive_id=COALESCE((SELECT canonical_id FROM archive_entry_aliases WHERE legacy_id=sqlc.arg(entry_id)),sqlc.arg(entry_id))
ORDER BY m.name,p.name,b.version;

-- name: ExamCanonicalEntryID :one
SELECT CAST(COALESCE((SELECT canonical_id FROM archive_entry_aliases WHERE legacy_id=sqlc.arg(entry_id)),sqlc.arg(entry_id)) AS INTEGER);

-- name: ExamDeleteAssignments :exec
DELETE FROM archive_assignments WHERE archive_id=sqlc.arg(entry_id);

-- name: ExamAddAssignment :exec
INSERT OR IGNORE INTO archive_assignments(archive_id,module_id,version)
VALUES(sqlc.arg(entry_id),sqlc.arg(module_id),sqlc.arg(version));

-- name: ExamPreferences :one
SELECT programs,degrees,versions FROM user_archive_preferences WHERE user_id=sqlc.arg(user_id);

-- name: ExamAccountQualification :one
SELECT p.id,COALESCE(sp.name,p.name) AS program,COALESCE(pq.degree,'') AS degree
FROM users u JOIN programs p ON p.id=u.program_id AND p.deleted_at IS NULL
LEFT JOIN program_qualifications pq ON pq.legacy_program_id=p.id
LEFT JOIN study_programs sp ON sp.id=pq.study_program_id WHERE u.id=sqlc.arg(user_id);

-- name: ExamSavePreferences :exec
INSERT INTO user_archive_preferences(user_id,programs,degrees,versions)
VALUES(sqlc.arg(user_id),sqlc.arg(programs),sqlc.arg(degrees),sqlc.arg(versions))
ON CONFLICT(user_id) DO UPDATE SET programs=excluded.programs,degrees=excluded.degrees,versions=excluded.versions;
