package events

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/fachschaftinformatik/web/internal/publicid"
)

func resolve(ctx context.Context, db publicid.Querier, namespace, ref string) (int64, error) {
	internal, err := publicid.Resolve(ctx, db, namespace, ref)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, err
	}
	id, err := strconv.ParseInt(internal, 10, 64)
	if err != nil {
		return 0, ErrNotFound
	}
	return id, nil
}

func (s *Service) references(ctx context.Context, e *Event) error {
	var err error
	e.ID, err = publicid.Lookup(ctx, s.db, "events", e.InternalID)
	if err != nil {
		return err
	}
	for _, link := range []struct {
		id        sql.NullInt64
		namespace string
		out       *string
	}{
		{e.LegacyPostID, "posts", &e.LegacyPostPublicID},
		{e.AlbumID, "albums", &e.AlbumPublicID},
		{e.AlbumCoverID, "media", &e.AlbumCoverPublicID},
	} {
		if link.id.Valid {
			*link.out, err = publicid.Lookup(ctx, s.db, link.namespace, strconv.FormatInt(link.id.Int64, 10))
			if err != nil {
				return err
			}
		}
	}
	return nil
}
