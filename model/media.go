package model

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/storage"
)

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

type GalleryItem struct {
	Image
	AlbumTitle string
	Visible    bool
}

type Media struct {
	db      *sql.DB
	q       *database.Queries
	storage storage.Provider
}

func NewMedia(db *sql.DB, objects storage.Provider) *Media {
	return &Media{db: db, q: database.New(db), storage: objects}
}

func previewPixels(size string) (int, bool) {
	switch size {
	case "200", "400", "600", "800", "1200", "1600":
		n, _ := strconv.Atoi(size)
		return n, true
	default:
		return 0, false
	}
}

func (s *Media) OpenCover(ctx context.Context, value, size string) (*storage.Object, error) {
	id, err := resolveStringID(ctx, s.db, "albums", value)
	if err != nil {
		return nil, err
	}
	pixels, ok := previewPixels(size)
	if !ok {
		return nil, ErrNotFound
	}
	path, err := s.q.GetAlbumCoverSource(ctx, id)
	if err != nil {
		return nil, notFound(err)
	}
	token, ok := sourceToken(path, "events/", "/cover/source")
	if !ok {
		return nil, ErrNotFound
	}
	return openImageObject(ctx, s.storage, storage.AlbumCoverPreviewKey(token, pixels), "image/jpeg")
}

func (s *Media) Open(ctx context.Context, value, size string) (*storage.Object, error) {
	id, err := resolveStringID(ctx, s.db, "media", value)
	if err != nil {
		return nil, err
	}
	row, err := s.q.GetPublicPhotoSource(ctx, id)
	if err != nil {
		return nil, notFound(err)
	}
	source := row.AccessKey
	token, ok := sourceToken(source, "media/", "/source")
	if !ok {
		token, source = id, storage.MediaSourceKey(id)
	}
	key, contentType := source, row.MimeType
	if size != "original" {
		pixels, ok := previewPixels(size)
		if !ok {
			return nil, ErrNotFound
		}
		key, contentType = storage.MediaPreviewKey(token, pixels), "image/jpeg"
	}
	obj, err := openImageObject(ctx, s.storage, key, contentType)
	if err != nil {
		return nil, err
	}
	if size == "original" && obj.Info.Size != row.Nbytes {
		obj.Close()
		return nil, fmt.Errorf("%w: invalid stored size for media %s", ErrStorage, value)
	}
	return obj, nil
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
	title := row.Title
	if strings.TrimSpace(title) == "" {
		title = "Fotoalbum"
	}
	a := Album{ID: id, Title: title, OriginalCount: int(row.PhotoCount)}
	if _, ok := sourceToken(row.CoverPath, "events/", "/cover/source"); ok {
		a.Cover = Image{ID: id, Title: title, Description: title, AlbumCover: true}
	} else {
		a.Cover = albumPhoto(row.PhotoID, title, title, 1, title)
	}
	return a, s.albumReferences(ctx, &a)
}

func (s *Media) AlbumPage(ctx context.Context, page, size int) ([]Album, int, error) {
	total, err := s.q.CountPublicAlbums(ctx)
	if err != nil {
		return nil, 0, err
	}
	offset, limit := pageOffsetLimit(page, size, int(total))
	rows, err := s.q.ListPublicAlbums(ctx, database.ListPublicAlbumsParams{PageOffset: offset, PageSize: limit})
	if err != nil {
		return nil, 0, err
	}
	albums := make([]Album, 0, len(rows))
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
	row, err := s.q.GetPublicAlbum(ctx, internal)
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
	album, err := s.q.GetPhotoAlbum(ctx, id)
	if err != nil {
		return "", notFound(err)
	}
	return lookupID(ctx, s.db, "albums", album)
}

func (s *Media) Photos(ctx context.Context, a Album, offset, limit int) ([]Image, error) {
	internal, err := resolveStringID(ctx, s.db, "albums", a.ID)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListAlbumPhotos(ctx, database.ListAlbumPhotosParams{
		Album: internal, PageSize: int64(min(100, max(1, limit))), PageOffset: int64(max(0, offset)),
	})
	if err != nil {
		return nil, err
	}
	images := make([]Image, 0, len(rows))
	for i, row := range rows {
		img := albumPhoto(row.ID, row.Title, row.Description, offset+i+1, a.Title)
		if img.ID, err = publicid.Lookup(ctx, s.db, "media", img.ID); err != nil {
			return nil, err
		}
		images = append(images, img)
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
	pos, err := s.q.GetPhotoPosition(ctx, database.GetPhotoPositionParams{Album: album, Photo: photo})
	return int(pos), notFound(err)
}

func (s *Media) CanManage(ctx context.Context, user int64) error {
	return requireEditorialRole(ctx, s.q, user)
}

func (s *Media) GalleryPage(ctx context.Context, user int64, page, size int) ([]GalleryItem, int, error) {
	if err := s.CanManage(ctx, user); err != nil {
		return nil, 0, err
	}
	total, err := s.q.CountGalleryPhotos(ctx)
	if err != nil {
		return nil, 0, err
	}
	offset, limit := pageOffsetLimit(page, size, int(total))
	rows, err := s.q.ListGalleryPhotos(ctx, database.ListGalleryPhotosParams{PageOffset: offset, PageSize: limit})
	if err != nil {
		return nil, 0, err
	}
	items := make([]GalleryItem, 0, len(rows))
	for i, row := range rows {
		img := albumPhoto(row.ID, row.Title, row.Description, int(offset)+i+1, row.AlbumTitle)
		if img.ID, err = publicid.Lookup(ctx, s.db, "media", img.ID); err != nil {
			return nil, 0, err
		}
		items = append(items, GalleryItem{Image: img, AlbumTitle: row.AlbumTitle, Visible: row.HomepageVisible != 0})
	}
	return items, int(total), nil
}

func (s *Media) SetHomepageVisibility(ctx context.Context, user int64, value string, visible bool) error {
	var selection int64
	if visible {
		selection = 1
	}
	if err := withTx(ctx, s.db, func(tx *sql.Tx, q *database.Queries) error {
		if err := requireEditorialRole(ctx, q, user); err != nil {
			return err
		}
		id, err := resolveStringID(ctx, tx, "media", value)
		if err != nil {
			return err
		}
		n, err := q.SetPhotoHomepageVisibility(ctx, database.SetPhotoHomepageVisibilityParams{ID: id, Visible: selection})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	}); err != nil {
		return err
	}
	audit.Content(ctx, audit.EventContentPhotoVisibility, "Fotos", "/media/manage")
	return nil
}

func (s *Media) Carousel(ctx context.Context) ([]Album, error) {
	rows, err := s.q.ListCarouselPhotos(ctx)
	if err != nil {
		return nil, err
	}
	slides := make([]Album, 0, len(rows))
	for i, row := range rows {
		a := Album{
			ID:    strconv.FormatInt(row.EventID, 10),
			Title: row.AlbumTitle,
			Cover: albumPhoto(row.ID, row.Title, row.Description, i+1, row.AlbumTitle),
		}
		if err := s.albumReferences(ctx, &a); err != nil {
			return nil, err
		}
		slides = append(slides, a)
	}
	return slides, nil
}

func (s *Media) albumReferences(ctx context.Context, a *Album) error {
	var err error
	if a.ID, err = publicid.Lookup(ctx, s.db, "albums", a.ID); err != nil {
		return err
	}
	if a.Cover.AlbumCover {
		a.Cover.ID = a.ID
		return nil
	}
	a.Cover.ID, err = publicid.Lookup(ctx, s.db, "media", a.Cover.ID)
	return err
}
