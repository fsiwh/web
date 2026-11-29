package media

import (
	"context"
	"database/sql"
	"errors"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/content"
	"github.com/fachschaftinformatik/web/internal/database"
)

var ErrForbidden = content.ErrForbidden

func galleryPermission(ctx context.Context, q *database.Queries, user int64) error {
	_, err := q.GetEditorialRole(ctx, user)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	return err
}

func (s *Service) CanManage(ctx context.Context, user int64) error {
	return galleryPermission(ctx, database.New(s.db), user)
}

type GalleryItem struct {
	Image
	AlbumTitle string
	Visible    bool
}

func (s *Service) GalleryPage(ctx context.Context, user int64, page, size int) ([]GalleryItem, int, error) {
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

func (s *Service) SetHomepageVisibility(ctx context.Context, user int64, value string, visible bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := database.New(tx)
	if err := galleryPermission(ctx, q, user); err != nil {
		return err
	}
	id, err := resolve(ctx, tx, "media", value)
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
