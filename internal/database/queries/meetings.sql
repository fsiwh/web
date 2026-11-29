-- name: CheckMeetingPublications :exec
SELECT id FROM meeting_publications LIMIT 0;

-- name: GetMeetingPublication :one
SELECT * FROM meeting_publications WHERE id = sqlc.arg(id);

-- name: OwnsMeetingPublication :one
SELECT CAST(EXISTS(
    SELECT 1 FROM meeting_publications WHERE id = sqlc.arg(id) AND owner = sqlc.arg(owner)
) AS INTEGER);

-- name: LockMeetingPublication :exec
-- Acquire the SQLite writer lock before rechecking the draft and its owner's permissions.
UPDATE meeting_publications SET id = id WHERE id = sqlc.arg(id);

-- name: SaveMeetingPublication :exec
INSERT INTO meeting_publications (id, owner, date, number, kind, filename, blob_key, bytes, sha256)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET date = excluded.date, number = excluded.number, kind = excluded.kind,
    filename = excluded.filename, blob_key = excluded.blob_key, bytes = excluded.bytes, sha256 = excluded.sha256;

-- name: PublishMeetingPublication :exec
UPDATE meeting_publications SET published = 1 WHERE id = sqlc.arg(id) AND owner = sqlc.arg(owner);

-- name: ListPublishedMeetingPublications :many
SELECT id, date, number, kind, bytes FROM meeting_publications WHERE published = 1 ORDER BY id;

-- name: GetPublishedMeetingDate :one
SELECT date FROM published_meetings WHERE year = sqlc.arg(year) AND number = sqlc.arg(number);

-- name: GetPublishedMeetingNumber :one
SELECT number FROM published_meetings WHERE date = sqlc.arg(date);

-- name: InsertPublishedMeeting :exec
INSERT INTO published_meetings (year, number, date) VALUES (?, ?, ?) ON CONFLICT DO NOTHING;

-- name: QueueMeetingBlobCleanup :exec
INSERT INTO meeting_blob_cleanup (blob_key) VALUES (?);

-- name: QueueFailedMeetingUploadCleanup :exec
INSERT OR IGNORE INTO meeting_blob_cleanup (blob_key) VALUES (?);

-- name: ListMeetingBlobCleanup :many
SELECT blob_key FROM meeting_blob_cleanup
WHERE NOT EXISTS (SELECT 1 FROM meeting_publications p WHERE p.blob_key = meeting_blob_cleanup.blob_key)
ORDER BY attempts, blob_key LIMIT 16;

-- name: RecordMeetingBlobCleanupFailure :exec
UPDATE meeting_blob_cleanup SET attempts = attempts + 1 WHERE blob_key = sqlc.arg(blob_key);

-- name: DeleteMeetingBlobCleanup :exec
DELETE FROM meeting_blob_cleanup WHERE blob_key = sqlc.arg(blob_key);

-- name: ListHistoricalMeetingFilenames :many
SELECT file FROM historical_meeting_documents ORDER BY file;

-- name: ListHistoricalMeetingDocuments :many
SELECT year, number, date, kind, file, note, bytes, sha256, sources
FROM historical_meeting_documents ORDER BY year DESC, date DESC, number DESC, file;

-- name: GetHistoricalMeetingBlobKey :one
SELECT blob_key FROM historical_meeting_documents WHERE file = sqlc.arg(file);
