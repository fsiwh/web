package media

import (
	"context"
	"strconv"
	"strings"

	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/storage"
)

func resolve(ctx context.Context, db publicid.Querier, namespace, ref string) (string, error) {
	internal, err := publicid.Resolve(ctx, db, namespace, ref)
	return internal, notFound(err)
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

func (s *Service) imageReference(ctx context.Context, image *Image) error {
	ref, err := publicid.Lookup(ctx, s.db, "media", image.ID)
	image.ID = ref
	return err
}

func (s *Service) albumReferences(ctx context.Context, album *Album) error {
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
