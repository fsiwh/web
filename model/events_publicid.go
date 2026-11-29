package model

import (
	"context"
	"database/sql"
	"strconv"

	"github.com/fachschaftinformatik/web/internal/publicid"
)

func (s *Events) references(ctx context.Context, e *Event) error {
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
