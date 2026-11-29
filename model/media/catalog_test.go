package media

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
	"github.com/fachschaftinformatik/web/internal/testobjects"
	objectstore "github.com/fachschaftinformatik/web/storage"
)

func mediaService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	path := testdb.Path(t)
	db, err := database.NewConnection(path)
	mustSucceed(t, err)
	t.Cleanup(func() { db.Close() })
	q := fixture.New(db)
	for _, seed := range []func(context.Context) error{q.SeedMediaUser, q.SeedMediaAlbums, q.SeedMediaPhotos, q.SelectSeedPhotos} {
		mustSucceed(t, seed(t.Context()))
	}
	storage := testobjects.New()
	for _, id := range []string{"100", "101", "102", "103", "104", "105", "106"} {
		for _, key := range []string{objectstore.MediaSourceKey(id), objectstore.MediaPreviewKey(id, 400)} {
			mustSucceed(t, storage.Upload(context.Background(), key, strings.NewReader("photo"), 5, "image/jpeg"))
		}
	}
	seedReferences(t, db)
	return NewService(db, storage), db
}

func mustSucceed(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestEventCoversUseOnlyTheirOwnRegisteredPreview(t *testing.T) {
	s, db := mediaService(t)
	err := fixture.New(db).SeedMediaCovers(t.Context())
	mustSucceed(t, err)
	key := objectstore.AlbumCoverPreviewKey("10", 400)
	mustSucceed(t, s.storage.Upload(context.Background(), key, strings.NewReader("cover"), 5, "application/octet-stream"))
	object, err := s.OpenCover(context.Background(), reference(t, db, "albums", "10"), "400")
	mustSucceed(t, err)
	value, err := io.ReadAll(object)
	object.Close()
	if err != nil || string(value) != "cover" || object.Info.ContentType != "image/jpeg" {
		t.Fatalf("cover bytes or type: %q, %v", value, err)
	}
	for _, tc := range []struct{ id, size string }{{"20", "400"}, {"30", "400"}, {"999", "400"}, {"010", "400"}, {"../10", "400"}, {"10", "original"}, {"10", "../source"}} {
		if tc.id == "10" || tc.id == "20" || tc.id == "30" {
			tc.id = reference(t, db, "albums", tc.id)
		}
		if _, err := s.OpenCover(context.Background(), tc.id, tc.size); !errors.Is(err, ErrNotFound) {
			t.Errorf("unregistered cover %s/%s: %v", tc.id, tc.size, err)
		}
	}
	albums, total, err := s.AlbumPage(context.Background(), 1, PageSize)
	mustSucceed(t, err)
	if total != 2 || len(albums) != 2 || !albums[1].Cover.AlbumCover || albums[1].Cover.ID != reference(t, db, "albums", "10") || albums[0].Cover.AlbumCover || albums[0].Cover.ID != reference(t, db, "media", "102") {
		t.Fatalf("configured covers and fallback: %+v", albums)
	}
}

func TestOpenHistoricalKeysAndProtections(t *testing.T) {
	s, db := mediaService(t)
	ctx := context.Background()
	for _, size := range []string{"original", "400"} {
		object, err := s.Open(ctx, reference(t, db, "media", "100"), size)
		mustSucceed(t, err)
		body, err := io.ReadAll(object)
		object.Close()
		if err != nil || string(body) != "photo" || object.Info.ContentType != "image/jpeg" || object.Info.Size != 5 {
			t.Fatalf("object: %+v, %q, %v", object.Info, body, err)
		}
	}
	for _, id := range []string{"100", "103", "104", "105", "106", "999", "../avatars/1/source", "avatars", "01", "+100", "0", "-1"} {
		if id == "103" || id == "104" || id == "105" || id == "106" {
			id = reference(t, db, "media", id)
		}
		if object, err := s.Open(ctx, id, "original"); !errors.Is(err, ErrNotFound) || object != nil {
			t.Errorf("id %q: object %v, error %v", id, object, err)
		}
	}
	for _, size := range []string{"source", "401", "0400", "../source", "400.jpg", ""} {
		if _, err := s.Open(ctx, reference(t, db, "media", "100"), size); !errors.Is(err, ErrNotFound) {
			t.Errorf("size %q: %v", size, err)
		}
	}
	if _, err := s.Open(ctx, reference(t, db, "media", "100"), "800"); !errors.Is(err, ErrStorage) {
		t.Errorf("missing preview: %v", err)
	}
	mustSucceed(t, fixture.New(db).AlterPhotoByteCount(t.Context()))
	if _, err := s.Open(ctx, reference(t, db, "media", "100"), "original"); !errors.Is(err, ErrStorage) {
		t.Errorf("mismatched source: %v", err)
	}
}
