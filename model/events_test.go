package model

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/testobjects"
	"github.com/fachschaftinformatik/web/storage"
)

func eventService(t *testing.T) (*Events, *sql.DB, *testobjects.Store) {
	t.Helper()
	db, err := database.NewConnection(testdb.Path(t))
	mustSucceed(t, err)
	t.Cleanup(func() { db.Close() })
	execFixture(t, db, `INSERT INTO users(id,email,name,password,role,active,verified) VALUES
		(1,'admin@council.example.invalid','Admin','unused','admin',1,1),
		(2,'editor@council.example.invalid','Editor','unused','editor',1,1),
		(3,'user@council.example.invalid','User','unused','user',1,1)`)
	objects := testobjects.New()
	return NewEvents(db, objects), db, objects
}

func eventPhoto(t *testing.T, width, height int) []byte {
	t.Helper()
	var b bytes.Buffer
	i := image.NewNRGBA(image.Rect(0, 0, width, height))
	i.Set(0, 0, color.NRGBA{R: 255, A: 255})
	mustSucceed(t, png.Encode(&b, i))
	return b.Bytes()
}

type pausedEventUpload struct {
	storage.Provider
	once             sync.Once
	started, release chan struct{}
}

func (s *pausedEventUpload) Upload(ctx context.Context, key string, input io.Reader, size int64, mime string) error {
	if err := s.Provider.Upload(ctx, key, input, size, mime); err != nil {
		return err
	}
	var err error
	s.once.Do(func() {
		close(s.started)
		select {
		case <-s.release:
		case <-ctx.Done():
			err = ctx.Err()
		}
	})
	return err
}

func TestEventSaveRechecksAuthorizationAfterUpload(t *testing.T) {
	s, db, objects := eventService(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	paused := &pausedEventUpload{Provider: s.storage, started: make(chan struct{}), release: make(chan struct{})}
	s.storage = paused
	photo := eventPhoto(t, 16, 24)
	finished := make(chan error, 1)
	go func() {
		_, err := s.Save(ctx, 1, "", EventDraft{Title: "Study group", Body: "We study together."}, "", &CoverUpload{Data: photo, Alt: "Study group"})
		finished <- err
	}()
	select {
	case <-paused.started:
	case err := <-finished:
		t.Fatalf("save stopped before storage: %v", err)
	case <-ctx.Done():
		t.Fatal("storage not reached")
	}
	probe, stop := context.WithTimeout(ctx, time.Second)
	_, err := database.New(db).SetUserActive(probe, database.SetUserActiveParams{ID: 1, Active: 0})
	stop()
	if err != nil {
		t.Fatalf("cannot revoke access during upload: %v", err)
	}
	close(paused.release)
	select {
	case err := <-finished:
		if !errors.Is(err, ErrForbidden) {
			t.Fatalf("save after revocation = %v, want forbidden", err)
		}
	case <-ctx.Done():
		t.Fatal("save did not finish")
	}
	if events, _, err := s.FindPage(ctx, time.Now(), 1, 20, false); err != nil || len(events) != 0 || objects.Len() != 0 {
		t.Fatalf("rejected save left %d events and %d objects: %v", len(events), objects.Len(), err)
	}
}
