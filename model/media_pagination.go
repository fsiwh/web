package model

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
)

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
