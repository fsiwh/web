package meetings

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/content"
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
	readStarted chan struct{}
	readRelease chan struct{}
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
	object, err := b.Store.GetObject(ctx, key)
	if err == nil && b.readStarted != nil {
		object.ReadCloser = &meetingReadBarrier{ReadCloser: object.ReadCloser, started: b.readStarted, release: b.readRelease}
		b.readStarted = nil
	}
	return object, err
}

type meetingReadBarrier struct {
	io.ReadCloser
	started, release chan struct{}
	once             sync.Once
}

func (r *meetingReadBarrier) Read(p []byte) (int, error) {
	r.once.Do(func() { close(r.started); <-r.release })
	return r.ReadCloser.Read(p)
}

type meetingBlobBeforeOpen struct {
	storage.Provider
	beforeOpen func()
}

func (b *meetingBlobBeforeOpen) GetObject(ctx context.Context, key string) (*storage.Object, error) {
	if before := b.beforeOpen; before != nil {
		b.beforeOpen = nil
		before()
	}
	return b.Provider.GetObject(ctx, key)
}

func persistentFixture(t *testing.T) (*Store, *meetingBlobs, func() *Store) {
	t.Helper()
	path := testdb.Path(t)
	b := &meetingBlobs{Store: testobjects.New()}
	open := func() *Store {
		db, err := database.NewConnection(path)
		mustSucceed(t, err)
		t.Cleanup(func() { db.Close() })
		s, err := NewStore(db, b)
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

func mustSucceed(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func execFixture(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), query, args...)
	mustSucceed(t, err)
}

func meetingSnapshot(t *testing.T, s *Store, p Publication, published bool) Publication {
	t.Helper()
	got, ok, err := s.GetContext(t.Context(), p.ID)
	if err != nil || !ok || got.Published != published || got.Filename != p.Filename || !bytes.Equal(got.Data, p.Data) {
		t.Fatalf("snapshot %q: found=%t published=%t filename=%q, %v", p.ID, ok, got.Published, got.Filename, err)
	}
	return got
}

func blobCount(t *testing.T, s *Store, b *meetingBlobs, objects, queued int) {
	t.Helper()
	var pending int
	err := s.db.QueryRow("SELECT count(*) FROM meeting_blob_cleanup").Scan(&pending)
	if err != nil || pending != queued || b.Len() != objects {
		t.Fatalf("objects=%d queue=%d, want %d/%d: %v", b.Len(), pending, objects, queued, err)
	}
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
	restored, err := NewStore(db, storage.RetainObjects(objects))
	mustSucceed(t, err)
	for _, check := range []struct {
		store *Store
		want  []byte
	}{{restored, original}, {s, draft.Data}} {
		got, ok, err := check.store.GetContext(t.Context(), draft.ID)
		if err != nil || !ok || !bytes.Equal(got.Data, check.want) {
			t.Fatalf("database did not resolve its own document bytes: %v", err)
		}
	}
}

func TestPersistentMeetingReusesContentAndRetriesCleanup(t *testing.T) {
	s, b, reopen := persistentFixture(t)
	p := meetingDraft("draft")
	mustSucceed(t, s.SaveContext(t.Context(), p))
	p.Filename = "renamed.pdf"
	mustSucceed(t, s.SaveContext(t.Context(), p))
	if b.uploads != 1 || b.Len() != 1 {
		t.Fatal("metadata edit uploaded duplicate content")
	}
	b.failDelete = true
	p.Data = []byte("%PDF-1.4\nreplacement\n%%EOF")
	if err := s.SaveContext(t.Context(), p); err != nil {
		t.Fatal("cleanup failure invalidated committed draft", err)
	}
	var queued int
	if err := s.db.QueryRow("SELECT count(*) FROM meeting_blob_cleanup").Scan(&queued); err != nil || queued != 1 {
		t.Fatal("superseded blob not queued", queued, err)
	}
	got, ok, err := s.GetContext(t.Context(), p.ID)
	if err != nil || !ok || !bytes.Equal(got.Data, p.Data) {
		t.Fatal("replacement not committed", err)
	}
	s = reopen()
	if err := s.CleanupBlobs(context.Background()); err == nil {
		t.Fatal("cleanup failure hidden")
	}
	b.failDelete = false
	mustSucceed(t, s.CleanupBlobs(context.Background()))
	if b.Len() != 1 {
		t.Fatal("obsolete draft blob retained after retry")
	}
	mustSucceed(t, s.PublishContext(t.Context(), p.ID, p.Owner))
	execFixture(t, s.db, "INSERT INTO meeting_blob_cleanup(blob_key) SELECT blob_key FROM meeting_publications WHERE id=?", p.ID)
	mustSucceed(t, s.CleanupBlobs(context.Background()))
	if _, _, err := s.GetContext(t.Context(), p.ID); err != nil {
		t.Fatal("cleanup deleted active publication", err)
	}
}

func TestMeetingReadAndPublishRecheckConcurrentChanges(t *testing.T) {
	for _, mode := range []string{"download and replace", "publish and replace", "publish and revoke"} {
		t.Run(mode, func(t *testing.T) {
			s, blobs, reopen := persistentFixture(t)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			p := meetingDraft("draft")
			mustSucceed(t, s.SaveContext(ctx, p))
			other := reopen()
			started, release := make(chan struct{}), make(chan struct{})
			blobs.readStarted, blobs.readRelease = started, release
			var unblock sync.Once
			resume := func() { unblock.Do(func() { close(release) }) }
			defer resume()
			finished := make(chan error, 1)
			go func() {
				if mode != "download and replace" {
					finished <- s.PublishContext(ctx, p.ID, p.Owner)
					return
				}
				got, ok, err := s.GetContext(ctx, p.ID)
				if err == nil && (!ok || !bytes.Equal(got.Data, p.Data)) {
					err = errors.New("download snapshot changed")
				}
				finished <- err
			}()
			select {
			case <-started:
			case err := <-finished:
				t.Fatalf("operation finished before reading: %v", err)
			case <-ctx.Done():
				t.Fatal("operation never reached storage")
			}
			want := p
			if mode == "publish and revoke" {
				_, err := other.db.ExecContext(ctx, "UPDATE users SET active=0 WHERE id=42")
				mustSucceed(t, err)
			} else {
				want.Data = []byte("%PDF-1.4\nreplacement\n%%EOF")
				mustSucceed(t, other.SaveContext(ctx, want))
			}
			resume()
			select {
			case err := <-finished:
				switch mode {
				case "download and replace":
					mustSucceed(t, err)
				case "publish and replace":
					if err == nil || errors.Is(err, context.DeadlineExceeded) {
						t.Fatalf("publishing concurrently replaced bytes: %v", err)
					}
				case "publish and revoke":
					if !errors.Is(err, content.ErrForbidden) {
						t.Fatalf("publication after account revocation: %v", err)
					}
				}
			case <-ctx.Done():
				t.Fatal("operation did not resume")
			}
			meetingSnapshot(t, s, want, false)
			blobCount(t, s, blobs, 1, 0)
		})
	}
}

func TestPersistentMeetingRetriesWhenSelectedBlobIsRetiredBeforeOpen(t *testing.T) {
	s, b, _ := persistentFixture(t)
	s.db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	p := meetingDraft("retry")
	mustSucceed(t, s.SaveContext(ctx, p))
	replacement := p
	replacement.Filename = "replacement.pdf"
	replacement.Data = []byte("%PDF-1.4\nreplacement\n%%EOF")
	s.blobs = &meetingBlobBeforeOpen{Provider: b, beforeOpen: func() {
		mustSucceed(t, s.SaveContext(ctx, replacement))
	}}
	got, ok, err := s.GetContext(ctx, p.ID)
	if err != nil || !ok || got.Filename != replacement.Filename || !bytes.Equal(got.Data, replacement.Data) || b.gets != 2 {
		t.Fatalf("expected one retry with a fresh snapshot, got %q (%d reads), found=%v, err=%v", got.Filename, b.gets, ok, err)
	}
}

type revokingMeetingUpload struct {
	storage.Provider
	revoke func() error
}

func (s revokingMeetingUpload) Upload(ctx context.Context, key string, input io.Reader, size int64, mime string) error {
	if err := s.Provider.Upload(ctx, key, input, size, mime); err != nil {
		return err
	}
	return s.revoke()
}

func TestPersistentMeetingSaveRechecksRevokedAccount(t *testing.T) {
	s, b, _ := persistentFixture(t)
	s.blobs = revokingMeetingUpload{Provider: b, revoke: func() error {
		_, err := s.db.Exec("UPDATE users SET role='user' WHERE id=42")
		return err
	}}
	if err := s.SaveContext(t.Context(), meetingDraft("draft")); !errors.Is(err, content.ErrForbidden) {
		t.Fatal("demoted account saved a draft", err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM meeting_publications").Scan(&count); err != nil || count != 0 || b.Len() != 0 {
		t.Fatal("revoked upload left content behind", count, err)
	}
}

func TestPersistentMeetingRestartOwnershipAndMetadataIndex(t *testing.T) {
	s, blobs, reopen := persistentFixture(t)
	ctx := t.Context()
	p := meetingDraft("first")
	p.Published = true // Save must not bypass Publish's checks.
	mustSucceed(t, s.SaveContext(ctx, p))
	mustSucceed(t, s.db.Close())
	s = reopen()
	copy := meetingSnapshot(t, s, p, false)
	copy.Data[0] = 'x'
	meetingSnapshot(t, s, p, false)
	foreign := p
	foreign.Owner = "43"
	if err := s.SaveContext(ctx, foreign); err == nil {
		t.Fatal("foreign owner replaced draft")
	}
	if err := s.PublishContext(ctx, p.ID, foreign.Owner); err == nil {
		t.Fatal("foreign owner published draft")
	}
	if all, err := s.AllContext(ctx); err != nil || len(all) != 0 {
		t.Fatal("draft became public", err)
	}
	mustSucceed(t, s.PublishContext(ctx, p.ID, p.Owner))
	s = reopen()
	mustSucceed(t, s.PublishContext(ctx, p.ID, p.Owner)) // idempotent after restart
	if err := s.SaveContext(ctx, p); err == nil {
		t.Fatal("published document changed")
	}
	gets := blobs.gets
	blobs.unavailable = true
	all, err := s.AllContext(ctx)
	if err != nil || len(all) != 1 || all[0].Date != p.Date || len(all[0].Documents) != 1 || blobs.gets != gets {
		t.Fatalf("published index lost metadata or opened storage: %+v, %v", all, err)
	}
	if d := all[0].Documents[0]; d.File != p.ID || d.Bytes != len(p.Data) || !d.Stored {
		t.Fatalf("incorrect metadata index: %+v", d)
	}
	if _, _, err := s.GetContext(ctx, p.ID); err == nil {
		t.Fatal("download hid unavailable blob")
	}
	p.ID = "unavailable"
	mustSucceed(t, s.SaveContext(ctx, p))
	if err := s.PublishContext(ctx, p.ID, p.Owner); err == nil {
		t.Fatal("published while original bytes were unavailable")
	}
}

func TestPersistentMeetingFailureCompensationAndIntegrity(t *testing.T) {
	s, b, reopen := persistentFixture(t)
	ctx := t.Context()
	p := meetingDraft("draft")
	mustSucceed(t, s.SaveContext(ctx, p))
	replacement := p
	replacement.Data = []byte("%PDF-1.4\nreplacement\n%%EOF")
	for _, mode := range []string{"upload", "sql", "failed compensation"} {
		t.Run(mode, func(t *testing.T) {
			b.fail = mode != "sql"
			b.failDelete = mode == "failed compensation"
			if mode == "sql" {
				execFixture(t, s.db, `CREATE TRIGGER reject_meeting BEFORE UPDATE ON meeting_publications BEGIN SELECT RAISE(ABORT,'rejected'); END`)
			}
			if err := s.SaveContext(ctx, replacement); err == nil {
				t.Fatal("failed replacement reported success")
			}
			if mode == "sql" {
				execFixture(t, s.db, `DROP TRIGGER reject_meeting`)
			}
			if b.failDelete {
				blobCount(t, s, b, 2, 1)
				s = reopen()
				b.failDelete = false
				mustSucceed(t, s.CleanupBlobs(ctx))
			}
			blobCount(t, s, b, 1, 0)
			meetingSnapshot(t, s, p, false)
		})
	}
	var key string
	mustSucceed(t, s.db.QueryRow(`SELECT blob_key FROM meeting_publications WHERE id=?`, p.ID).Scan(&key))
	mustSucceed(t, b.Store.Upload(ctx, key, bytes.NewReader(make([]byte, len(p.Data))), int64(len(p.Data)), "application/pdf"))
	if _, _, err := s.GetContext(ctx, p.ID); err == nil {
		t.Fatal("corrupt blob accepted")
	}
	if err := s.PublishContext(ctx, p.ID, p.Owner); err == nil {
		t.Fatal("corrupt blob published")
	}
}

func TestPersistentMeetingConcurrentIdentity(t *testing.T) {
	s, _, reopen := persistentFixture(t)
	other := reopen()
	p, q := meetingDraft("a"), meetingDraft("b")
	q.Date = "2028-10-29"
	mustSucceed(t, s.SaveContext(t.Context(), p))
	mustSucceed(t, other.SaveContext(t.Context(), q))
	start := make(chan struct{})
	results := make(chan error, 2)
	go func() { <-start; results <- s.PublishContext(t.Context(), p.ID, p.Owner) }()
	go func() { <-start; results <- other.PublishContext(t.Context(), q.ID, q.Owner) }()
	close(start)
	a, b := <-results, <-results
	if (a == nil) == (b == nil) {
		t.Fatalf("expected exactly one publication: %v, %v", a, b)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM meeting_publications WHERE published=1").Scan(&count); err != nil || count != 1 {
		t.Fatal("conflicting publications committed", count, err)
	}
}

func TestPersistentMeetingCatalogAndMatchingDocuments(t *testing.T) {
	s, _, _ := persistentFixture(t)
	p := meetingDraft("invitation")
	p.Owner = "raw-session-credential"
	if err := s.SaveContext(t.Context(), p); err == nil {
		t.Fatal("session credential accepted as persistent owner")
	}
	p.Owner = "42"
	mustSucceed(t, s.SaveContext(t.Context(), p))
	mustSucceed(t, s.PublishContext(t.Context(), p.ID, p.Owner))
	p.ID, p.Kind = "minutes", "Protokoll"
	mustSucceed(t, s.SaveContext(t.Context(), p))
	mustSucceed(t, s.PublishContext(t.Context(), p.ID, p.Owner))
	all, err := s.AllContext(t.Context())
	if err != nil || len(all) != 1 || len(all[0].Documents) != 2 {
		t.Fatal("matching documents not grouped", err)
	}
	p.ID, p.Number = "dateconflict", 46
	mustSucceed(t, s.SaveContext(t.Context(), p))
	if err := s.PublishContext(t.Context(), p.ID, p.Owner); err == nil {
		t.Fatal("same date accepted for another number")
	}
	execFixture(t, s.db, `INSERT INTO historical_meeting_documents(file,year,number,date,kind,note,bytes,sha256,sources,blob_key) VALUES('old.pdf',2020,1,'2020-01-02','Einladung','',1,'hash','[]','historical')`)
	historical := Meeting{Date: "2020-01-02", Number: 1}
	p.ID, p.Date, p.Number = "historical", historical.Date, historical.Number+1
	mustSucceed(t, s.SaveContext(t.Context(), p))
	if err := s.PublishContext(t.Context(), p.ID, p.Owner); err == nil {
		t.Fatal("curated meeting identity overwritten")
	}
}
