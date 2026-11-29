package media

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/storage"
)

type Service struct {
	db      *sql.DB
	storage storage.Provider
}

func NewService(db *sql.DB, objects storage.Provider) *Service {
	return &Service{db: db, storage: objects}
}

var ErrNotFound = errors.New("Das Bild wurde nicht gefunden.")
var ErrStorage = errors.New("Der Bildspeicher ist nicht erreichbar.")

func (s *Service) OpenCover(ctx context.Context, value, size string) (*storage.Object, error) {
	id, err := resolve(ctx, s.db, "albums", value)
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

func (s *Service) Open(ctx context.Context, value, size string) (*storage.Object, error) {
	id, err := resolve(ctx, s.db, "media", value)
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
