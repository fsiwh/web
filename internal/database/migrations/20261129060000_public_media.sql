-- +goose Up
CREATE VIEW IF NOT EXISTS public_photos AS
SELECT m.id, m.event_id, COALESCE(m.title, '') AS title,
       COALESCE(m.description, '') AS description, m.access_key, m.mime_type,
       m.nbytes, m.created_at, m.homepage_visible,
       e.title AS album_title, e.created_at AS album_created_at
FROM media m JOIN events e ON e.id = m.event_id
WHERE m.deleted_at IS NULL AND e.deleted_at IS NULL
  AND m.mime_type IN ('image/jpeg', 'image/png', 'image/gif', 'image/webp', 'image/bmp');

CREATE VIEW IF NOT EXISTS public_albums AS
SELECT e.id, e.title, COALESCE(e.cover_path, '') AS cover_path, e.created_at,
       (SELECT COUNT(*) FROM public_photos p WHERE p.event_id = e.id) AS photo_count,
       (SELECT p.id FROM public_photos p WHERE p.event_id = e.id
        ORDER BY p.created_at DESC, p.id DESC LIMIT 1) AS photo_id
FROM events e
WHERE e.deleted_at IS NULL AND EXISTS (SELECT 1 FROM public_photos p WHERE p.event_id = e.id);

-- +goose Down
DROP VIEW IF EXISTS public_albums;
DROP VIEW IF EXISTS public_photos;
