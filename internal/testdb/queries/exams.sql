-- name: SeedMasterQualification :exec
INSERT INTO program_qualifications (legacy_program_id, study_program_id, degree) VALUES (4, 1, 'Master');

-- name: SeedMasterVersion :exec
INSERT INTO program_versions (program_id, name) VALUES (4, '2024');

-- name: SeedSharedExamChecksum :exec
UPDATE archive SET checksum = sqlc.arg(checksum) WHERE id IN (100, 101);

-- name: SeedSharedExamObject :exec
INSERT INTO archive_objects (checksum, blob_key, nbytes) VALUES (sqlc.arg(checksum), 'archive/100/source.pdf', 5);
