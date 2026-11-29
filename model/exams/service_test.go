package exams

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
	"github.com/fachschaftinformatik/web/internal/testobjects"
	objectstore "github.com/fachschaftinformatik/web/storage"
)

func examsService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	db, err := database.OpenContext(t.Context(), testdb.Path(t))
	mustSucceed(t, err)
	t.Cleanup(func() { db.Close() })
	execFixture(t, db, `
INSERT INTO programs (id,name) VALUES (1,'Informatik (B. Sc.)'),(2,'Informatik (M. Sc.)');
INSERT INTO program_versions (program_id,name) VALUES (1,'2017'),(1,'2023'),(2,'2023');
INSERT INTO modules (id,program_id,name,alias) VALUES (10,1,'Datenbanken','SQL'),(11,2,'Datenbanken II',NULL),(12,1,'Ohne Upload',NULL);
INSERT INTO users (id,email,name,password,active,verified) VALUES (1,'archive@council.example.invalid','Person','unused',1,1);
INSERT INTO archive (id,group_id,user_id,module_id,version,exam_date,is_latest,access_key,mime_type,nbytes,checksum) VALUES
(100,100,1,10,'2017','2024-01-01',0,'old','application/pdf',5,'checksum'),
(101,100,1,10,'2017','2024-01-01',1,'latest','application/pdf',5,'checksum'),
(102,102,1,10,'2023','2026-01-01',1,'new','application/pdf',5,'checksum'),
(103,103,1,11,'2023','2025-01-01',1,'master','application/pdf',5,'checksum');`)
	seedPublicIDs(t, db, "modules", "10", "11", "12")
	seedPublicIDs(t, db, "programs", "1", "2")
	seedPublicIDs(t, db, "documents", "100", "101", "102", "103")
	seedPublicIDs(t, db, "users", "1")
	storage := testobjects.New()
	for _, value := range []string{"100", "101", "102", "103"} {
		mustSucceed(t, storage.Upload(t.Context(), "archive/"+value+"/source.pdf", strings.NewReader("%PDF-"), 5, "application/pdf"))
	}
	return NewService(db, storage), db
}

func seedPublicIDs(t *testing.T, db *sql.DB, namespace string, ids ...string) {
	t.Helper()
	for _, id := range ids {
		_, err := publicid.Ensure(t.Context(), db, namespace, id)
		mustSucceed(t, err)
	}
}

func testPublicID(t *testing.T, db *sql.DB, namespace, id string) string {
	t.Helper()
	value, err := publicid.Lookup(t.Context(), db, namespace, id)
	mustSucceed(t, err)
	return value
}

func testInternalID(t *testing.T, db *sql.DB, namespace, id string) string {
	t.Helper()
	value, err := publicid.Resolve(t.Context(), db, namespace, id)
	mustSucceed(t, err)
	return value
}

func TestPersistentCatalogLatestRevisionsAndFilters(t *testing.T) {
	s, db := examsService(t)
	catalog := loadCatalog(t, s)
	modules := catalog.FindModules(Filter{})
	if len(modules) != 2 || modules[0].ID != testPublicID(t, db, "modules", "10") || len(modules[0].Exams) != 2 || modules[0].Exams[0].ID != testPublicID(t, db, "documents", "102") || modules[0].Exams[1].ID != testPublicID(t, db, "documents", "101") {
		t.Fatalf("latest grouped uploads: %+v", modules)
	}
	for _, tc := range []struct {
		filter Filter
		count  int
	}{
		{Filter{Query: " SQL "}, 2},
		{Filter{Programs: []string{testPublicID(t, db, "programs", "2")}, Degrees: []string{"master"}}, 1},
		{Filter{Degrees: []string{"bachelor", "master"}, Versions: []string{"2017", "2023"}}, 3},
		{Filter{Degrees: []string{"master"}, Versions: []string{"2017"}}, 0},
	} {
		if got := len(catalog.FindExams(tc.filter)); got != tc.count {
			t.Fatalf("filter %+v: got %d want %d", tc.filter, got, tc.count)
		}
	}
	if module, ok := catalog.FindModule(testPublicID(t, db, "modules", "12"), Filter{}); !ok || len(module.Exams) != 0 {
		t.Fatal("empty existing module lost its URL")
	}
	execFixture(t, db, `UPDATE programs SET deleted_at='2026-01-01T00:00:00Z' WHERE id=1`)
	if catalog := loadCatalog(t, s); len(catalog.FindExams(Filter{})) != 1 {
		t.Fatal("deleted programme exposed exam documents")
	}
}

func TestPersistentDownloadsRetainHistoricalKeysAndCheckMetadata(t *testing.T) {
	s, db := examsService(t)
	if got := downloadedExam(t, s, 1, testPublicID(t, db, "documents", "100")); got != "%PDF-" {
		t.Fatal("historical revision or V1 object key lost")
	}
	execFixture(t, db, `UPDATE archive SET nbytes=100 WHERE id=101`)
	expectOpenError(t, s, ErrStorage, 1, testPublicID(t, db, "documents", "101"))
	execFixture(t, db, `UPDATE archive SET deleted_at='2026-01-01T00:00:00Z' WHERE id=100`)
	for _, value := range []string{testPublicID(t, db, "documents", "100"), "999", "../100", "0"} {
		expectOpenError(t, s, ErrNotFound, 1, value)
	}
}

func mustSucceed(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func must(t *testing.T) func(any, error) {
	t.Helper()
	return func(_ any, err error) {
		t.Helper()
		mustSucceed(t, err)
	}
}

func execFixture(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	_, err := db.ExecContext(t.Context(), query, args...)
	mustSucceed(t, err)
}

func saveDraft(t *testing.T, ctx context.Context, s *Service, owner int64, input SubmissionDraft) UploadResult {
	t.Helper()
	saved, err := s.SaveDraft(ctx, owner, input)
	mustSucceed(t, err)
	return saved
}

func pendingDraft(t *testing.T, ctx context.Context, s *Service, owner int64, input SubmissionDraft) UploadResult {
	t.Helper()
	saved := saveDraft(t, ctx, s, owner, input)
	mustSucceed(t, s.Submit(ctx, owner, saved.SubmissionID))
	return saved
}

func reviewedSubmission(t *testing.T, ctx context.Context, s *Service, id string) Submission {
	t.Helper()
	current, err := s.Submission(ctx, 2, id, true)
	mustSucceed(t, err)
	return current
}

func loadCatalog(t *testing.T, s *Service) Catalog {
	t.Helper()
	catalog, err := s.Catalog(t.Context())
	mustSucceed(t, err)
	return catalog
}

func expectReadable(t *testing.T, s *Service, reader int64, id string) {
	t.Helper()
	object, err := s.Open(t.Context(), reader, id)
	mustSucceed(t, err)
	mustSucceed(t, object.Close())
}

func storedExam(t *testing.T, db *sql.DB, id string) database.Archive {
	t.Helper()
	internal, err := resolveID(t.Context(), db, "documents", id)
	mustSucceed(t, err)
	entry, err := database.New(db).GetArchiveEntry(t.Context(), internal)
	mustSucceed(t, err)
	return entry
}

func revisionHead(t *testing.T, db *sql.DB, groupID int64) int64 {
	t.Helper()
	entry, err := database.New(db).GetLatestByGroupId(t.Context(), groupID)
	mustSucceed(t, err)
	return entry.ID
}

func downloadedExam(t *testing.T, s *Service, reader int64, id string) string {
	t.Helper()
	object, err := s.Open(t.Context(), reader, id)
	mustSucceed(t, err)
	contents, err := io.ReadAll(object)
	mustSucceed(t, errors.Join(err, object.Close()))
	return string(contents)
}

func expectError(t *testing.T, operation string, want, err error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: got %v, want %v", operation, err, want)
	}
}

func expectOpenError(t *testing.T, s *Service, want error, reader int64, id string) {
	t.Helper()
	object, err := s.Open(t.Context(), reader, id)
	if object != nil {
		object.Close()
	}
	expectError(t, "open document "+id, want, err)
}

func TestCleanupRetiresOnlyVerifiedRedundantObjects(t *testing.T) {
	const target, copyKey, pdf = "archive/100/source.pdf", "archive/101/source.pdf", "%PDF-"
	for _, corrupt := range []string{target, copyKey} {
		t.Run(corrupt, func(t *testing.T) {
			ctx := t.Context()
			s, db := examsService(t)
			q := fixture.New(db)
			checksum := fmt.Sprintf("%x", sha256.Sum256([]byte(pdf)))
			mustSucceed(t, q.SeedSharedExamChecksum(ctx, checksum))
			mustSucceed(t, q.SeedSharedExamObject(ctx, checksum))
			mustSucceed(t, q.SeedRedundantExamObject(ctx, checksum))
			store := s.storage.(*testobjects.Store)
			s.storage = objectstore.RetainObjects(store)
			mustSucceed(t, store.Upload(ctx, corrupt, strings.NewReader("wrong"), 5, "application/pdf"))
			if err := s.CleanupBlobs(ctx); !errors.Is(err, ErrStorage) {
				t.Fatalf("cleanup with invalid checksum: %v", err)
			}
			pending, err := q.RedundantExamObjectPending(ctx)
			if err != nil || !pending {
				t.Fatalf("invalid object retired: pending=%t, %v", pending, err)
			}
			mustSucceed(t, store.Upload(ctx, corrupt, strings.NewReader(pdf), 5, "application/pdf"))
			mustSucceed(t, s.CleanupBlobs(ctx))
			pending, err = q.RedundantExamObjectPending(ctx)
			if err != nil || pending {
				t.Fatalf("verified object not retired: pending=%t, %v", pending, err)
			}
			if got := downloadedExam(t, s, 1, testPublicID(t, db, "documents", "101")); got != pdf {
				t.Fatalf("historical download bytes: %q", got)
			}
			retained, err := store.GetObject(ctx, copyKey)
			mustSucceed(t, err)
			mustSucceed(t, retained.Close())
		})
	}
}
