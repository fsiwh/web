package media

import (
	"context"
	"strconv"

	"github.com/fachschaftinformatik/web/internal/database"
)

func (s *Service) Carousel(ctx context.Context) ([]Album, error) {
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
