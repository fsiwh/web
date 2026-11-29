package posts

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
