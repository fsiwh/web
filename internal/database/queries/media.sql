-- name: CountPublicAlbums :one
SELECT COUNT(*) FROM public_albums;

-- name: ListPublicAlbums :many
SELECT * FROM public_albums ORDER BY created_at DESC, id DESC LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: GetPublicAlbum :one
SELECT * FROM public_albums WHERE id = CAST(sqlc.arg(id) AS TEXT);

-- name: GetPhotoAlbum :one
SELECT event_id FROM public_photos WHERE id = CAST(sqlc.arg(id) AS TEXT);

-- name: ListAlbumPhotos :many
SELECT id, title, description FROM public_photos WHERE event_id = CAST(sqlc.arg(album) AS TEXT)
ORDER BY created_at DESC, id DESC LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: GetPhotoPosition :one
SELECT (SELECT COUNT(*) FROM public_photos p WHERE p.event_id = photo.event_id
        AND (p.created_at, p.id) > (photo.created_at, photo.id))
FROM public_photos photo
WHERE photo.id = CAST(sqlc.arg(photo) AS TEXT) AND photo.event_id = CAST(sqlc.arg(album) AS TEXT);

-- name: ListCarouselPhotos :many
SELECT event_id, album_title, id, title, description FROM public_photos
WHERE homepage_visible = 1 ORDER BY created_at DESC, id DESC;

-- name: CountGalleryPhotos :one
SELECT COUNT(*) FROM public_photos;

-- name: ListGalleryPhotos :many
SELECT id, title, description, album_title, homepage_visible FROM public_photos
ORDER BY album_created_at DESC, event_id DESC, created_at DESC, id DESC
LIMIT sqlc.arg(page_size) OFFSET sqlc.arg(page_offset);

-- name: SetPhotoHomepageVisibility :execrows
UPDATE photos SET homepage_visible = sqlc.arg(visible)
WHERE id = CAST(sqlc.arg(id) AS TEXT)
  AND EXISTS (SELECT 1 FROM public_photos p WHERE p.id = photos.id);

-- name: GetPublicPhotoSource :one
SELECT mime_type, nbytes, access_key FROM public_photos WHERE id = CAST(sqlc.arg(id) AS TEXT);

-- name: GetAlbumCoverSource :one
SELECT COALESCE(cover_path, '') FROM albums WHERE id = CAST(sqlc.arg(id) AS TEXT) AND deleted_at IS NULL;
