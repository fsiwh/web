-- name: SeedMasterVersion :exec
INSERT INTO regulations (program_id, year) VALUES (4, '2024');

-- name: SeedSharedExamChecksum :exec
UPDATE exams SET checksum = sqlc.arg(checksum) WHERE id IN (100, 101);

-- name: SeedSharedExamObject :exec
INSERT INTO blobs (checksum, blob_key, nbytes) VALUES (sqlc.arg(checksum), 'archive/100/source.pdf', 5);
