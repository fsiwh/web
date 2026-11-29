-- name: ExamQueueObjectCleanup :exec
INSERT OR IGNORE INTO archive_blob_cleanup(blob_key) VALUES(sqlc.arg(blob_key));

-- name: ExamQueueRetiredObjects :exec
INSERT OR IGNORE INTO archive_blob_cleanup(blob_key) SELECT blob_key FROM archive_objects o WHERE NOT EXISTS(SELECT 1 FROM archive a WHERE a.checksum=o.checksum);

-- name: ExamQueueRetiredLegacyObjects :exec
INSERT OR IGNORE INTO archive_blob_cleanup(blob_key) SELECT c.blob_key FROM archive_legacy_copies c WHERE NOT EXISTS(SELECT 1 FROM archive a WHERE a.checksum=c.checksum);

-- name: ExamRemoveRetiredObjects :exec
DELETE FROM archive_objects WHERE NOT EXISTS(SELECT 1 FROM archive a WHERE a.checksum=archive_objects.checksum);

-- name: ExamObject :one
SELECT blob_key,nbytes FROM archive_objects WHERE checksum=sqlc.arg(checksum);

-- name: ExamAttachObject :execrows
INSERT INTO archive_objects(checksum,blob_key,nbytes) VALUES(sqlc.arg(checksum),sqlc.arg(blob_key),sqlc.arg(nbytes)) ON CONFLICT(checksum) DO NOTHING;

-- name: ExamObjectCleanupBatch :many
SELECT blob_key FROM archive_blob_cleanup WHERE NOT EXISTS(SELECT 1 FROM archive_objects o WHERE o.blob_key=archive_blob_cleanup.blob_key) LIMIT 16;

-- name: ExamRemoveObjectCleanup :exec
DELETE FROM archive_blob_cleanup WHERE blob_key=sqlc.arg(blob_key);

-- name: ExamLegacyObjectBatch :many
SELECT c.blob_key,c.checksum,o.blob_key AS target,o.nbytes FROM archive_legacy_copies c JOIN archive_objects o ON o.checksum=c.checksum ORDER BY c.blob_key LIMIT 16;

-- name: ExamObjectStillActive :one
SELECT CAST(EXISTS(SELECT 1 FROM archive_objects WHERE checksum=sqlc.arg(checksum) AND blob_key=sqlc.arg(blob_key)) AS INTEGER);

-- name: ExamRemoveLegacyObject :exec
DELETE FROM archive_legacy_copies WHERE blob_key=sqlc.arg(blob_key);

-- name: ExamDownload :one
SELECT a.nbytes,a.user_id,COALESCE(r.status,'approved') AS status,COALESCE(o.blob_key,'') AS blob_key,a.checksum
FROM archive a LEFT JOIN archive_objects o ON o.checksum=a.checksum AND o.nbytes=a.nbytes LEFT JOIN archive_requests r ON r.id=a.request_id
WHERE a.id=sqlc.arg(id) AND a.deleted_at IS NULL AND a.mime_type='application/pdf'
AND EXISTS(SELECT 1 FROM archive_placements b JOIN modules m ON m.id=b.module_id AND m.deleted_at IS NULL JOIN programs p ON p.id=m.program_id AND p.deleted_at IS NULL
 WHERE b.archive_id=COALESCE((SELECT canonical_id FROM archive_entry_aliases WHERE legacy_id=a.id),a.id));

-- name: ExamDownloadAccess :one
SELECT a.user_id,COALESCE(r.status,'approved') AS status FROM archive a LEFT JOIN archive_requests r ON r.id=a.request_id
WHERE a.id=sqlc.arg(id) AND a.deleted_at IS NULL;

-- name: ExamParentStatus :one
SELECT COALESCE(r.status,'approved') AS status FROM archive a LEFT JOIN archive_requests r ON r.id=a.request_id WHERE a.id=sqlc.arg(id);

-- name: ExamOriginalOwner :one
SELECT user_id FROM archive WHERE group_id=sqlc.arg(group_id) ORDER BY edit_version,id LIMIT 1;

-- name: ExamMaxEditVersion :one
SELECT CAST(MAX(edit_version) AS INTEGER) FROM archive WHERE group_id=sqlc.arg(group_id);
