-- name: ExamRemoveRetiredBlobs :exec
DELETE FROM blobs WHERE NOT EXISTS (SELECT 1 FROM exams AS a WHERE a.checksum = blobs.checksum);

-- name: ExamBlob :one
SELECT blob_key, nbytes FROM blobs WHERE checksum = sqlc.arg(checksum);

-- name: ExamAttachBlob :execrows
INSERT INTO blobs (checksum, blob_key, nbytes)
VALUES (sqlc.arg(checksum), sqlc.arg(blob_key), sqlc.arg(nbytes))
ON CONFLICT(checksum) DO NOTHING;

-- name: ExamDownload :one
SELECT a.nbytes, a.user_id, COALESCE(r.status, 'approved') AS status,
       COALESCE(o.blob_key, '') AS blob_key, a.checksum
FROM exams AS a
LEFT JOIN blobs AS o ON o.checksum = a.checksum AND o.nbytes = a.nbytes
LEFT JOIN submissions AS r ON r.id = a.request_id
WHERE a.id = sqlc.arg(id) AND a.deleted_at IS NULL AND a.mime_type = 'application/pdf'
  AND EXISTS (
      SELECT 1 FROM archive_placements AS b
      JOIN modules AS m ON m.id = b.module_id AND m.deleted_at IS NULL
      JOIN programs AS p ON p.id = m.program_id AND p.deleted_at IS NULL
      WHERE b.archive_id = a.id
  );

-- name: ExamDownloadAccess :one
SELECT a.user_id, COALESCE(r.status, 'approved') AS status
FROM exams AS a
LEFT JOIN submissions AS r ON r.id = a.request_id
WHERE a.id = sqlc.arg(id) AND a.deleted_at IS NULL;
