-- name: SeedMediaUser :exec
INSERT INTO users (id,email,name,password,private) VALUES (1,'media@council.example.invalid','Private uploader','unused',1);

-- name: SeedMediaAlbums :exec
INSERT INTO albums (id,title,created_at,deleted_at) VALUES (10,'Sommerfest','2025-01-01T00:00:00Z',NULL),(20,'LAN','2026-01-01T00:00:00Z',NULL),(30,'Deleted','2027-01-01T00:00:00Z','2027-01-02T00:00:00Z'),(40,'Empty','2024-01-01T00:00:00Z',NULL);

-- name: SeedMediaPhotos :exec
INSERT INTO photos (id,event_id,user_id,title,description,access_key,mime_type,nbytes,created_at,deleted_at) VALUES
(99,10,1,'Older','Older photograph','older','image/jpeg',5,'2025-01-01T00:00:00Z',NULL),
(100,10,1,'Echter Titel','Echter Alternativtext','not-a-blob-path','image/jpeg',5,'2026-01-01T00:00:00Z',NULL),
(101,10,1,NULL,NULL,'fallback','image/jpeg',5,'2026-01-01T00:00:00Z',NULL),
(102,20,1,'New','Description','new','image/jpeg',5,'2026-01-02T00:00:00Z',NULL),
(103,20,1,'Deleted','Hidden','deleted','image/jpeg',5,'2026-01-03T00:00:00Z','2026-01-04T00:00:00Z'),
(104,30,1,'Deleted album','Hidden','deleted-album','image/jpeg',5,'2026-01-01T00:00:00Z',NULL),
(105,20,1,'SVG','Hidden','svg','image/svg+xml',5,'2026-01-01T00:00:00Z',NULL),
(106,20,1,'HTML','Hidden','html','text/html',5,'2026-01-01T00:00:00Z',NULL);

-- name: SelectSeedPhotos :exec
UPDATE photos SET homepage_visible = 1;

-- name: ClearSeedPhotoSelection :exec
UPDATE photos SET homepage_visible = 0;

-- name: SeedMediaCovers :exec
UPDATE albums SET cover_path = CASE id WHEN 10 THEN 'events/10/cover/source'
WHEN 20 THEN 'avatars/1/source' WHEN 30 THEN 'events/30/cover/source' WHEN 40 THEN 'events/40/cover/source' END;

-- name: AlterPhotoByteCount :exec
UPDATE photos SET nbytes = 6 WHERE id = 100;

-- name: AddSelectedPhoto :exec
INSERT INTO photos(id,event_id,user_id,access_key,mime_type,nbytes,homepage_visible)
VALUES(sqlc.arg(id),20,1,CAST(sqlc.arg(id) AS TEXT),'image/jpeg',5,1);

-- name: AddDefaultPhoto :exec
INSERT INTO photos(id,event_id,user_id,title,access_key,mime_type,nbytes)
VALUES(107,10,1,'New','107','image/jpeg',5);

-- name: DefaultPhotoSelection :one
SELECT homepage_visible FROM photos WHERE id = 107;

-- name: SetMediaTestUser :exec
UPDATE users SET role = ?, active = ?, verified = ? WHERE id = 1;

-- name: DeleteSeedPhoto :exec
UPDATE photos SET deleted_at = '2026-01-01T00:00:00Z' WHERE id = 108;

-- name: MoveSeedPhoto :exec
UPDATE photos SET event_id = 20 WHERE id = 100;

-- name: DeleteSeedAlbum :exec
UPDATE albums SET deleted_at = '2026-10-18T00:00:00Z' WHERE id = 20;

-- name: ListMediaFixtureIdentities :many
SELECT 'albums' AS namespace, CAST(id AS TEXT) AS record_id FROM albums
UNION ALL SELECT 'media', CAST(id AS TEXT) FROM photos;
