package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/storage"
)

type Media struct {
	db      *sql.DB
	storage storage.Provider
}

func NewMedia(db *sql.DB, objects storage.Provider) *Media {
	return &Media{db: db, storage: objects}
}

func (s *Media) OpenCover(ctx context.Context, value, size string) (*storage.Object, error) {
	id, err := resolveStringID(ctx, s.db, "albums", value)
	if err != nil {
		return nil, err
	}
	switch size {
	case "200", "400", "600", "800", "1200", "1600":
	default:
		return nil, ErrNotFound
	}
	path, err := database.New(s.db).GetAlbumCoverSource(ctx, id)
	if err != nil {
		return nil, notFound(err)
	}
	token, ok := sourceToken(path, "events/", "/cover/source")
	if !ok {
		return nil, ErrNotFound
	}
	if s.storage == nil {
		return nil, ErrStorage
	}
	pixels, _ := strconv.Atoi(size)
	object, err := s.storage.GetObject(ctx, storage.AlbumCoverPreviewKey(token, pixels))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStorage, err)
	}
	if object.Info.Size <= 0 {
		object.Close()
		return nil, ErrStorage
	}
	object.Info.ContentType = "image/jpeg"
	return object, nil
}

func (s *Media) Open(ctx context.Context, value, size string) (*storage.Object, error) {
	id, err := resolveStringID(ctx, s.db, "media", value)
	if err != nil {
		return nil, err
	}
	row, err := database.New(s.db).GetPublicPhotoSource(ctx, id)
	if err != nil {
		return nil, notFound(err)
	}
	source := row.AccessKey
	token, ok := sourceToken(source, "media/", "/source")
	if !ok {
		// Legacy access keys were unrelated to object paths.
		token, source = id, storage.MediaSourceKey(id)
	}
	key := source
	if size != "original" {
		switch size {
		case "200", "400", "600", "800", "1200", "1600":
			pixels, _ := strconv.Atoi(size)
			key = storage.MediaPreviewKey(token, pixels)
		default:
			return nil, ErrNotFound
		}
	}
	if s.storage == nil {
		return nil, ErrStorage
	}
	object, err := s.storage.GetObject(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStorage, err)
	}
	if object.Info.Size <= 0 || (size == "original" && object.Info.Size != row.Nbytes) {
		object.Close()
		return nil, fmt.Errorf("%w: invalid stored size for media %s", ErrStorage, value)
	}
	object.Info.ContentType = row.MimeType
	if size != "original" {
		object.Info.ContentType = "image/jpeg"
	}
	return object, nil
}

func albumPhoto(id int64, title, description string, number int, albumTitle string) Image {
	if strings.TrimSpace(title) == "" {
		title = fmt.Sprintf("%s – Bild %d", albumTitle, number)
	}
	if strings.TrimSpace(description) == "" || strings.HasPrefix(description, "Photo by ") || strings.HasPrefix(description, "Video by ") {
		description = title
	}
	return Image{ID: strconv.FormatInt(id, 10), Title: title, Description: description}
}

func (s *Media) album(ctx context.Context, row database.PublicAlbum) (Album, error) {
	id := strconv.FormatInt(row.ID, 10)
	a := Album{ID: id, Title: row.Title, OriginalCount: int(row.PhotoCount)}
	if strings.TrimSpace(a.Title) == "" {
		a.Title = "Fotoalbum"
	}
	if _, ok := sourceToken(row.CoverPath, "events/", "/cover/source"); ok {
		a.Cover = Image{ID: id, Title: a.Title, Description: a.Title, AlbumCover: true}
	} else {
		a.Cover = albumPhoto(row.PhotoID, a.Title, a.Title, 1, a.Title)
	}
	err := s.albumReferences(ctx, &a)
	return a, err
}

func pageBounds(page, size, total int) (offset, limit int64) {
	size = min(100, max(1, size))
	page = max(1, min(page, max(1, (total+size-1)/size)))
	return int64((page - 1) * size), int64(size)
}

func (s *Media) AlbumPage(ctx context.Context, page, size int) ([]Album, int, error) {
	q := database.New(s.db)
	total, err := q.CountPublicAlbums(ctx)
	if err != nil {
		return nil, 0, err
	}
	offset, limit := pageBounds(page, size, int(total))
	rows, err := q.ListPublicAlbums(ctx, database.ListPublicAlbumsParams{PageOffset: offset, PageSize: limit})
	if err != nil {
		return nil, 0, err
	}
	var albums []Album
	for _, row := range rows {
		a, err := s.album(ctx, row)
		if err != nil {
			return nil, 0, err
		}
		albums = append(albums, a)
	}
	return albums, int(total), nil
}

func (s *Media) Album(ctx context.Context, id string) (Album, error) {
	internal, err := resolveStringID(ctx, s.db, "albums", id)
	if err != nil {
		return Album{}, err
	}
	row, err := database.New(s.db).GetPublicAlbum(ctx, internal)
	if err != nil {
		return Album{}, notFound(err)
	}
	return s.album(ctx, row)
}

func (s *Media) ItemAlbum(ctx context.Context, value string) (string, error) {
	id, err := resolveStringID(ctx, s.db, "media", value)
	if err != nil {
		return "", err
	}
	album, err := database.New(s.db).GetPhotoAlbum(ctx, id)
	if err != nil {
		return "", notFound(err)
	}
	return publicid.Lookup(ctx, s.db, "albums", strconv.FormatInt(album, 10))
}

func (s *Media) Photos(ctx context.Context, a Album, offset, limit int) ([]Image, error) {
	internal, err := resolveStringID(ctx, s.db, "albums", a.ID)
	if err != nil {
		return nil, err
	}
	rows, err := database.New(s.db).ListAlbumPhotos(ctx, database.ListAlbumPhotosParams{
		Album: internal, PageSize: int64(min(100, max(1, limit))), PageOffset: int64(max(0, offset)),
	})
	if err != nil {
		return nil, err
	}
	var images []Image
	for i, row := range rows {
		image := albumPhoto(row.ID, row.Title, row.Description, offset+i+1, a.Title)
		if err := s.imageReference(ctx, &image); err != nil {
			return nil, err
		}
		images = append(images, image)
	}
	return images, nil
}

func (s *Media) PhotoPosition(ctx context.Context, album, photo string) (int, error) {
	album, err := resolveStringID(ctx, s.db, "albums", album)
	if err != nil {
		return 0, err
	}
	photo, err = resolveStringID(ctx, s.db, "media", photo)
	if err != nil {
		return 0, err
	}
	position, err := database.New(s.db).GetPhotoPosition(ctx, database.GetPhotoPositionParams{Album: album, Photo: photo})
	return int(position), notFound(err)
}

func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func galleryPermission(ctx context.Context, q *database.Queries, user int64) error {
	_, err := q.GetEditorialRole(ctx, user)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	return err
}

func (s *Media) CanManage(ctx context.Context, user int64) error {
	return galleryPermission(ctx, database.New(s.db), user)
}

type GalleryItem struct {
	Image
	AlbumTitle string
	Visible    bool
}

func (s *Media) GalleryPage(ctx context.Context, user int64, page, size int) ([]GalleryItem, int, error) {
	if err := s.CanManage(ctx, user); err != nil {
		return nil, 0, err
	}
	q := database.New(s.db)
	total, err := q.CountGalleryPhotos(ctx)
	if err != nil {
		return nil, 0, err
	}
	offset, limit := pageBounds(page, size, int(total))
	rows, err := q.ListGalleryPhotos(ctx, database.ListGalleryPhotosParams{PageOffset: offset, PageSize: limit})
	if err != nil {
		return nil, 0, err
	}
	var items []GalleryItem
	for i, row := range rows {
		image := albumPhoto(row.ID, row.Title, row.Description, int(offset)+i+1, row.AlbumTitle)
		if err := s.imageReference(ctx, &image); err != nil {
			return nil, 0, err
		}
		items = append(items, GalleryItem{Image: image, AlbumTitle: row.AlbumTitle, Visible: row.HomepageVisible != 0})
	}
	return items, int(total), nil
}

func (s *Media) SetHomepageVisibility(ctx context.Context, user int64, value string, visible bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := database.New(tx)
	if err := galleryPermission(ctx, q, user); err != nil {
		return err
	}
	id, err := resolveStringID(ctx, tx, "media", value)
	if err != nil {
		return err
	}
	var selection int64
	if visible {
		selection = 1
	}
	n, err := q.SetPhotoHomepageVisibility(ctx, database.SetPhotoHomepageVisibilityParams{ID: id, Visible: selection})
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	audit.Content(ctx, "content.photo_visibility", "Fotos", "/media/manage")
	return nil
}

func (s *Media) Carousel(ctx context.Context) ([]Album, error) {
	rows, err := database.New(s.db).ListCarouselPhotos(ctx)
	if err != nil {
		return nil, err
	}
	var slides []Album
	for i, row := range rows {
		a := Album{ID: strconv.FormatInt(row.EventID, 10), Title: row.AlbumTitle}
		a.Cover = albumPhoto(row.ID, row.Title, row.Description, i+1, a.Title)
		if err := s.albumReferences(ctx, &a); err != nil {
			return nil, err
		}
		slides = append(slides, a)
	}
	return slides, nil
}

const MediaPageSize = 24

type Image struct {
	ID, Title, Description string
	AlbumCover             bool
}

type Album struct {
	ID, Title     string
	OriginalCount int
	Cover         Image
}

func sourceToken(key, prefix, suffix string) (string, bool) {
	token := strings.TrimSuffix(strings.TrimPrefix(key, prefix), suffix)
	if key != prefix+token+suffix {
		return "", false
	}
	if publicid.Valid(token) || storage.ValidObjectToken(token) {
		return token, true
	}
	n, err := strconv.ParseInt(token, 10, 64)
	return token, err == nil && n > 0 && strconv.FormatInt(n, 10) == token
}

func (s *Media) imageReference(ctx context.Context, image *Image) error {
	ref, err := publicid.Lookup(ctx, s.db, "media", image.ID)
	image.ID = ref
	return err
}

func (s *Media) albumReferences(ctx context.Context, album *Album) error {
	var err error
	album.ID, err = publicid.Lookup(ctx, s.db, "albums", album.ID)
	if err != nil {
		return err
	}
	if album.Cover.AlbumCover {
		album.Cover.ID = album.ID
		return nil
	}
	return s.imageReference(ctx, &album.Cover)
}
