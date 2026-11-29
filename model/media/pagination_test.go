package media

import (
	"errors"
	"testing"

	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
)

func TestAlbumAndPhotoPaginationUsePublicMetadata(t *testing.T) {
	s, db := mediaService(t)
	ctx := t.Context()
	q := fixture.New(db)
	albums, total, err := s.AlbumPage(ctx, 1, 1)
	if err != nil || total != 2 || len(albums) != 1 || albums[0].ID != reference(t, db, "albums", "20") || albums[0].OriginalCount != 1 {
		t.Fatalf("summaries: %+v %d %v", albums, total, err)
	}
	for _, id := range []string{"30", "40"} {
		id = reference(t, db, "albums", id)
		if _, err := s.Album(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Fatalf("album %s: %v", id, err)
		}
	}
	a, err := s.Album(ctx, reference(t, db, "albums", "10"))
	mustSucceed(t, err)
	photos, err := s.Photos(ctx, a, 0, 2)
	if err != nil || len(photos) != 2 || photos[1].ID != reference(t, db, "media", "100") {
		t.Fatalf("photo page: %+v %v", photos, err)
	}
	if actual := photos[1]; actual.Title != "Echter Titel" || actual.Description != "Echter Alternativtext" {
		t.Errorf("lost explicit metadata: %+v", actual)
	}
	if fallback := photos[0]; fallback.Title != "Sommerfest – Bild 1" || fallback.Description != fallback.Title {
		t.Errorf("lost fallback metadata: %+v", fallback)
	}
	if second, err := s.Photos(ctx, a, 1, 1); err != nil || len(second) != 1 || second[0].ID != photos[1].ID {
		t.Fatalf("nonzero offset did not preserve photo ordering: %+v, %v", second, err)
	}
	position, err := s.PhotoPosition(ctx, a.ID, reference(t, db, "media", "100"))
	if err != nil || position != 1 {
		t.Fatalf("position %d %v", position, err)
	}
	if _, err := s.PhotoPosition(ctx, a.ID, reference(t, db, "media", "102")); !errors.Is(err, ErrNotFound) {
		t.Fatal("photo from another album resolved")
	}
	for _, item := range []string{"99", "100", "101"} {
		if album, err := s.ItemAlbum(ctx, reference(t, db, "media", item)); err != nil || album != reference(t, db, "albums", "10") {
			t.Fatalf("item %s: album %q, %v", item, album, err)
		}
	}
	for _, item := range []string{"100", "103", "104", "105", "106", "999", "0100", "+100", "0", "-1", "", "100/400", "9223372036854775808"} {
		if item == "103" || item == "104" || item == "105" || item == "106" {
			item = reference(t, db, "media", item)
		}
		if album, err := s.ItemAlbum(ctx, item); !errors.Is(err, ErrNotFound) || album != "" {
			t.Errorf("invisible item %q: album %q, %v", item, album, err)
		}
	}
	for _, id := range []int64{107, 108} {
		mustSucceed(t, q.AddSelectedPhoto(ctx, id))
	}
	mustSucceed(t, q.DeleteSeedPhoto(ctx))
	seedReferences(t, db)
	if page, total, err := s.AlbumPage(ctx, 1, 1); err != nil || total != 2 || len(page) != 1 || page[0].OriginalCount != 2 {
		t.Fatalf("added and deleted photo counts: %+v, %d, %v", page, total, err)
	}
	if _, err := s.ItemAlbum(ctx, reference(t, db, "media", "108")); !errors.Is(err, ErrNotFound) {
		t.Fatal("deleted item still resolved", err)
	}
	mustSucceed(t, q.MoveSeedPhoto(ctx))
	if album, err := s.ItemAlbum(ctx, reference(t, db, "media", "100")); err != nil || album != reference(t, db, "albums", "20") {
		t.Fatalf("moved item: album %q, %v", album, err)
	}
	if _, err := s.ItemAlbum(ctx, reference(t, db, "media", "99")); err != nil {
		t.Fatalf("item in smaller album: %v", err)
	}
	mustSucceed(t, q.DeleteSeedAlbum(ctx))
	if _, err := s.ItemAlbum(ctx, reference(t, db, "media", "100")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("item in newly deleted album: %v", err)
	}
}
