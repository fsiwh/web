-- name: CheckMeetings :exec
SELECT id FROM meetings LIMIT 0;

-- name: GetMeeting :one
SELECT * FROM meetings WHERE id = sqlc.arg(id);

-- name: OwnsMeeting :one
SELECT CAST(EXISTS(
    SELECT 1 FROM meetings WHERE id = sqlc.arg(id) AND owner = sqlc.arg(owner)
) AS INTEGER);

-- name: LockMeeting :exec
-- Acquire the SQLite writer lock before rechecking the draft and its owner's permissions.
UPDATE meetings SET id = id WHERE id = sqlc.arg(id);

-- name: SaveMeeting :exec
INSERT INTO meetings (id, owner, date, number, kind, filename, blob_key, bytes, sha256)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
ON CONFLICT(id) DO UPDATE SET date = excluded.date, number = excluded.number, kind = excluded.kind,
    filename = excluded.filename, blob_key = excluded.blob_key, bytes = excluded.bytes, sha256 = excluded.sha256;

-- name: PublishMeeting :exec
UPDATE meetings SET published = 1 WHERE id = sqlc.arg(id) AND owner = sqlc.arg(owner);

-- name: ListPublishedMeetings :many
SELECT id, date, number, kind, bytes FROM meetings WHERE published = 1 ORDER BY id;

-- name: GetMeetingDate :one
SELECT date FROM meeting_dates WHERE year = sqlc.arg(year) AND number = sqlc.arg(number);

-- name: GetMeetingNumber :one
SELECT number FROM meeting_dates WHERE date = sqlc.arg(date);

-- name: InsertMeetingDate :exec
INSERT INTO meeting_dates (year, number, date) VALUES (?, ?, ?) ON CONFLICT DO NOTHING;
