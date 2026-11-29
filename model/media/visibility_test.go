package media

import (
	"errors"
	"slices"
	"testing"

	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
)

func TestHomepageSelectionDoesNotHidePublicPhotos(t *testing.T) {
	s, db := mediaService(t)
	ctx := t.Context()
	q := fixture.New(db)
	mustSucceed(t, q.ClearSeedPhotoSelection(ctx))
	mustSucceed(t, q.SetMediaTestUser(ctx, fixture.SetMediaTestUserParams{Role: "editor", Active: 1, Verified: 1}))
	photo := reference(t, db, "media", "101")
	albumID := reference(t, db, "albums", "10")
	if slides, err := s.Carousel(ctx); err != nil || len(slides) != 0 {
		t.Fatalf("unselected carousel: %+v %v", slides, err)
	}
	mustSucceed(t, s.SetHomepageVisibility(ctx, 1, photo, true))
	slides, err := s.Carousel(ctx)
	if err != nil || len(slides) != 1 || slides[0].Cover.ID != photo || slides[0].ID != albumID {
		t.Fatalf("selected slide: %+v %v", slides, err)
	}
	second := reference(t, db, "media", "100")
	mustSucceed(t, s.SetHomepageVisibility(ctx, 1, second, true))
	if slides, err := s.Carousel(ctx); err != nil || len(slides) != 2 {
		t.Fatalf("two selected photos: %+v %v", slides, err)
	}
	mustSucceed(t, s.SetHomepageVisibility(ctx, 1, photo, false))
	a, err := s.Album(ctx, albumID)
	if err != nil || a.OriginalCount != 3 {
		t.Fatalf("public album changed: %+v %v", a, err)
	}
	images, err := s.Photos(ctx, a, 0, 10)
	if err != nil || len(images) != 3 {
		t.Fatalf("public photos changed: %+v %v", images, err)
	}
	if _, err := s.ItemAlbum(ctx, photo); err != nil {
		t.Fatalf("unselected viewer disappeared: %v", err)
	}
	if _, err := s.PhotoPosition(ctx, albumID, photo); err != nil {
		t.Fatalf("unselected position disappeared: %v", err)
	}
	mustSucceed(t, q.AddDefaultPhoto(ctx))
	seedReferences(t, db)
	if selected, err := q.DefaultPhotoSelection(ctx); err != nil || selected != 0 {
		t.Fatalf("new photo auto-selected: %d %v", selected, err)
	}
	items, _, err := s.GalleryPage(ctx, 1, 1, 12)
	mustSucceed(t, err)
	if !slices.ContainsFunc(items, func(item GalleryItem) bool { return item.ID == photo && !item.Visible }) {
		t.Fatal("unselected photo missing or still selected in management", items)
	}
}

func TestHomepageSelectionRequiresActiveVerifiedStaff(t *testing.T) {
	s, db := mediaService(t)
	ctx := t.Context()
	q := fixture.New(db)
	photo := reference(t, db, "media", "101")
	for _, tc := range []fixture.SetMediaTestUserParams{
		{Role: "user", Active: 1, Verified: 1},
		{Role: "admin", Verified: 1},
		{Role: "editor", Active: 1},
	} {
		mustSucceed(t, q.SetMediaTestUser(ctx, tc))
		if err := s.SetHomepageVisibility(ctx, 1, photo, true); !errors.Is(err, ErrForbidden) {
			t.Fatalf("unauthorized mutation: %v", err)
		}
		if _, _, err := s.GalleryPage(ctx, 1, 1, 12); !errors.Is(err, ErrForbidden) {
			t.Fatalf("unauthorized management: %v", err)
		}
	}
	mustSucceed(t, q.SetMediaTestUser(ctx, fixture.SetMediaTestUserParams{Role: "admin", Active: 1, Verified: 1}))
	for _, id := range []string{"103", "104", "105", "106"} {
		if err := s.SetHomepageVisibility(ctx, 1, reference(t, db, "media", id), true); !errors.Is(err, ErrNotFound) {
			t.Fatalf("non-public media %s: %v", id, err)
		}
	}
}
