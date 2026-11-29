package model

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"sync"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/testobjects"
	"github.com/fachschaftinformatik/web/storage"
)

type meetingBlobs struct {
	sync.Mutex
	*testobjects.Store
	fail        bool
	failDelete  bool
	unavailable bool
	gets        int
	uploads     int
}

func (b *meetingBlobs) Upload(ctx context.Context, key string, r io.Reader, size int64, mime string) error {
	b.Lock()
	b.uploads++
	fail := b.fail
	b.Unlock()
	if err := b.Store.Upload(ctx, key, r, size, mime); err != nil {
		return err
	}
	if fail {
		return errors.New("upload failed after writing")
	}
	return nil
}

func (b *meetingBlobs) Delete(ctx context.Context, key string) error {
	if b.failDelete {
		return errors.New("delete unavailable")
	}
	return b.Store.Delete(ctx, key)
}

func (b *meetingBlobs) GetObject(ctx context.Context, key string) (*storage.Object, error) {
	b.Lock()
	defer b.Unlock()
	b.gets++
	if b.unavailable {
		return nil, errors.New("blob unavailable")
	}
	return b.Store.GetObject(ctx, key)
}

func persistentFixture(t *testing.T) (*Meetings, *meetingBlobs, func() *Meetings) {
	t.Helper()
	path := testdb.Path(t)
	b := &meetingBlobs{Store: testobjects.New()}
	open := func() *Meetings {
		db, err := database.NewConnection(path)
		mustSucceed(t, err)
		t.Cleanup(func() { db.Close() })
		s, err := NewMeetings(db, b)
		mustSucceed(t, err)
		return s
	}
	s := open()
	execFixture(t, s.db, `INSERT INTO users(id,email,name,password,role,active,verified) VALUES
		(1,'first@example.org','First','hash','admin',1,1),
		(42,'owner@example.org','Owner','hash','editor',1,1),
		(43,'other@example.org','Other','hash','editor',1,1)`)
	return s, b, open
}

func meetingDraft(id string) Publication {
	return Publication{ID: id, Owner: "42", Date: "2028-10-28", Number: 45, Kind: "Einladung", Filename: "sitzung.pdf", Data: []byte("%PDF-1.4\nmeeting\n%%EOF")}
}

func TestRestoreCanReadSupersededDocumentWithoutRestoringObjects(t *testing.T) {
	s, _, _ := persistentFixture(t)
	objects := testobjects.New()
	s.blobs = storage.RetainObjects(objects)
	draft := meetingDraft("rollback-draft")
	original := draft.Data
	mustSucceed(t, s.SaveContext(t.Context(), draft))
	var seq int
	var name, source string
	mustSucceed(t, s.db.QueryRow("PRAGMA database_list").Scan(&seq, &name, &source))
	backup := filepath.Join(t.TempDir(), "restored.db")
	mustSucceed(t, database.Backup(t.Context(), source, backup))
	draft.Data = []byte("%PDF-1.4\nreplacement\n%%EOF")
	mustSucceed(t, s.SaveContext(t.Context(), draft))
	db, err := database.NewConnection(backup)
	mustSucceed(t, err)
	defer db.Close()
	restored, err := NewMeetings(db, storage.RetainObjects(objects))
	mustSucceed(t, err)
	for _, check := range []struct {
		store *Meetings
		want  []byte
	}{{restored, original}, {s, draft.Data}} {
		got, ok, err := check.store.GetContext(t.Context(), draft.ID)
		if err != nil || !ok || !bytes.Equal(got.Data, check.want) {
			t.Fatalf("restored read failed: found=%t err=%v", ok, err)
		}
	}
}
