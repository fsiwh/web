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
