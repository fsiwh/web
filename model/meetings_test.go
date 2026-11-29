package model

import (
	"bytes"
	"context"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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

type stalledMeetingBlobs struct {
	*meetingBlobs
	stage   string
	started chan struct{}
}

func (b *stalledMeetingBlobs) Upload(ctx context.Context, key string, r io.Reader, size int64, mime string) error {
	if err := b.meetingBlobs.Upload(ctx, key, r, size, mime); err != nil {
		return err
	}
	if b.stage == "save" {
		close(b.started)
		<-ctx.Done()
		return ctx.Err()
	}
	return nil
}

func (b *stalledMeetingBlobs) GetObject(ctx context.Context, key string) (*storage.Object, error) {
	object, err := b.meetingBlobs.GetObject(ctx, key)
	if err == nil && (b.stage == "get" || b.stage == "publish") {
		object.ReadCloser = &cancelledMeetingReader{ReadCloser: object.ReadCloser, ctx: ctx, started: b.started}
	}
	return object, err
}

func (b *stalledMeetingBlobs) Delete(ctx context.Context, key string) error {
	if b.stage == "cleanup" {
		close(b.started)
		<-ctx.Done()
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return b.meetingBlobs.Delete(ctx, key)
}

type cancelledMeetingReader struct {
	io.ReadCloser
	ctx     context.Context
	started chan struct{}
}

func (r *cancelledMeetingReader) Read([]byte) (int, error) {
	close(r.started)
	<-r.ctx.Done()
	return 0, r.ctx.Err()
}

func TestMeetingCancellationRollsBackAndReleasesDatabase(t *testing.T) {
	for _, stage := range []string{"save", "get", "publish", "cleanup"} {
		t.Run(stage, func(t *testing.T) {
			s, blobs, _ := persistentFixture(t)
			db := s.db
			b := &stalledMeetingBlobs{meetingBlobs: blobs, started: make(chan struct{})}
			s.blobs = b
			p := meetingDraft("cancelled-operation")
			mustSucceed(t, s.SaveContext(t.Context(), p))
			if stage == "cleanup" {
				mustSucceed(t, blobs.Store.Upload(t.Context(), "obsolete", strings.NewReader("obsolete"), 8, "application/pdf"))
				execFixture(t, db, `INSERT INTO jobs(kind,dedupe_key,payload) VALUES('delete_blob','blob:obsolete','{"key":"obsolete"}')`)
			}
			b.stage = stage
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			finished := make(chan error, 1)
			go func() {
				switch stage {
				case "save":
					replacement := p
					replacement.Data = []byte("%PDF-1.4\nreplacement\n%%EOF")
					finished <- s.SaveContext(ctx, replacement)
				case "get":
					_, _, err := s.GetContext(ctx, p.ID)
					finished <- err
				case "publish":
					finished <- s.PublishContext(ctx, p.ID, p.Owner)
				case "cleanup":
					finished <- s.CleanupBlobs(ctx)
				}
			}()
			select {
			case <-b.started:
			case err := <-finished:
				t.Fatalf("operation ended before storage stalled: %v", err)
			case <-time.After(2 * time.Second):
				t.Fatal("operation did not reach storage")
			}
			probe, stop := context.WithTimeout(context.Background(), time.Second)
			_, probeErr := db.ExecContext(probe, "UPDATE users SET name=name WHERE id=42")
			stop()
			if probeErr != nil {
				t.Fatal("stalled storage blocked unrelated database work", probeErr)
			}
			cancel()
			select {
			case err := <-finished:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation lost: %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("cancelled operation retained database lock")
			}
			b.stage = ""
			recovery, done := context.WithTimeout(context.Background(), 2*time.Second)
			defer done()
			got, ok, err := s.GetContext(recovery, p.ID)
			if err != nil || !ok || !bytes.Equal(got.Data, p.Data) || got.Published {
				t.Fatal("cancelled operation changed draft or leaked lock", got, err)
			}
			var foreignKeys, queued int
			if err := db.QueryRowContext(recovery, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil || foreignKeys != 1 {
				t.Fatal("cancellation lost FK enforcement", foreignKeys, err)
			}
			mustSucceed(t, db.QueryRowContext(recovery, "SELECT count(*) FROM jobs WHERE kind='delete_blob'").Scan(&queued))
			if stage == "cleanup" {
				if queued != 1 {
					t.Fatal("cancelled deletion was not retained for retry", queued)
				}
				mustSucceed(t, s.CleanupBlobs(recovery))
			} else if queued != 0 {
				t.Fatal("upload compensation failed", queued)
			}
			if b.Len() != 1 {
				t.Fatal("cancelled operation leaked objects or deleted active content", b.Len())
			}
		})
	}
}
