-- name: GetEvent :one
SELECT sqlc.embed(events),
       CAST(EXISTS(SELECT 1 FROM public_albums album WHERE album.id = events.gallery_album_id) AS INTEGER) AS album_has_photos
FROM events WHERE events.deleted_at IS NULL AND events.id = sqlc.arg(id);

-- name: GetEventByPost :one
SELECT sqlc.embed(events),
       CAST(EXISTS(SELECT 1 FROM public_albums album WHERE album.id = events.gallery_album_id) AS INTEGER) AS album_has_photos
FROM events WHERE deleted_at IS NULL AND legacy_post_id = sqlc.arg(legacy_post_id);

-- name: GetEventCover :one
SELECT cover_key, cover_alt, cover_width, cover_height
FROM events WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: LockEventWriter :exec
UPDATE events SET id = id WHERE id = sqlc.narg(id);

-- name: CreateEvent :exec
INSERT INTO events(id, title, body, body_format, event_date, location, user_id, cover_key, cover_alt, cover_width, cover_height)
VALUES (sqlc.arg(id), sqlc.arg(title), sqlc.arg(body), sqlc.arg(body_format), sqlc.arg(event_date), sqlc.arg(location),
        sqlc.arg(user_id), sqlc.arg(cover_key), sqlc.arg(cover_alt), sqlc.arg(cover_width), sqlc.arg(cover_height));

-- name: UpdateEvent :exec
UPDATE events SET title = sqlc.arg(title), body = sqlc.arg(body), body_format = sqlc.arg(body_format),
       event_date = sqlc.arg(event_date), location = sqlc.arg(location), cover_key = sqlc.arg(cover_key), cover_alt = sqlc.arg(cover_alt),
       cover_width = sqlc.arg(cover_width), cover_height = sqlc.arg(cover_height), updated_at = strftime('%Y-%m-%dT%H:%M:%SZ','now')
WHERE id = sqlc.arg(id);

-- name: ClearEventCover :exec
UPDATE events SET gallery_cover_id = NULL WHERE id = sqlc.arg(id);

-- name: CountEvents :one
WITH scheduled AS (
    SELECT source_status, COALESCE(NULLIF(event_date, ''), source_published_at) AS sort_date
    FROM events WHERE deleted_at IS NULL
)
SELECT COUNT(*) FROM scheduled
WHERE NOT CAST(sqlc.arg(upcoming_only) AS BOOLEAN) OR (source_status != 'cancelled' AND
      (sort_date = '' OR CASE WHEN length(sort_date) = 10 THEN sort_date >= CAST(sqlc.arg(today) AS TEXT)
                             ELSE sort_date >= CAST(sqlc.arg(midnight) AS TEXT) END));

-- name: ListEvents :many
WITH scheduled AS (
    SELECT id, source_status, COALESCE(NULLIF(event_date, ''), source_published_at) AS sort_date
    FROM events WHERE deleted_at IS NULL
), classified AS (
    SELECT id, sort_date, source_status != 'cancelled' AND
           (sort_date = '' OR CASE WHEN length(sort_date) = 10 THEN sort_date >= CAST(sqlc.arg(today) AS TEXT)
                                  ELSE sort_date >= CAST(sqlc.arg(midnight) AS TEXT) END) AS upcoming
    FROM scheduled
)
SELECT sqlc.embed(events),
       CAST(EXISTS(SELECT 1 FROM public_albums album WHERE album.id = events.gallery_album_id) AS INTEGER) AS album_has_photos
FROM classified JOIN events ON events.id = classified.id
WHERE NOT CAST(sqlc.arg(upcoming_only) AS BOOLEAN) OR upcoming
ORDER BY upcoming DESC, CASE WHEN upcoming THEN COALESCE(NULLIF(sort_date, ''), '9999') END ASC,
         sort_date DESC, events.id DESC
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);
