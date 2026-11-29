package exams

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
)

func submission(t *testing.T, db *sql.DB) SubmissionDraft {
	return SubmissionDraft{ModuleID: testPublicID(t, db, "modules", "10"), Version: "2023", Date: "2026-02-12", Documents: [][]byte{[]byte("%PDF-1.7\nfirst\n%%EOF")}}
}

func TestMultiplePersistentUploadsAndAuthorizedRevision(t *testing.T) {
	s, db := reviewService(t)
	ctx := t.Context()
	_, err := database.New(db).SetUserRole(ctx, database.SetUserRoleParams{ID: 1, Role: "admin"})
	mustSucceed(t, err)
	input := submission(t, db)
	first := pendingDraft(t, ctx, s, 1, input)
	mustSucceed(t, s.Review(ctx, 1, first.SubmissionID, true))
	second := input
	second.Documents = [][]byte{[]byte("%PDF-1.7\nsecond\n%%EOF")}
	other := pendingDraft(t, ctx, s, 1, second)
	mustSucceed(t, s.Review(ctx, 1, other.SubmissionID, true))
	original := storedExam(t, db, first.IDs[0])
	if distinct := storedExam(t, db, other.IDs[0]); distinct.GroupID == original.GroupID || distinct.IsLatest != 1 || original.IsLatest != 1 {
		t.Fatal("independent PDFs were treated as revisions of one another")
	}
	expectReadable(t, NewService(db, s.storage), 1, first.IDs[0])
	input.RevisionOf = first.IDs[0]
	if _, err := s.SaveDraft(ctx, 3, input); !errors.Is(err, ErrForbidden) {
		t.Fatal("ordinary account revised another owner's reconstruction")
	}
	updated := pendingDraft(t, ctx, s, 2, input)
	mustSucceed(t, s.Review(ctx, 1, updated.SubmissionID, true))
	if latest := storedExam(t, db, updated.IDs[0]); latest.EditVersion != 2 || latest.IsLatest != 1 || storedExam(t, db, first.IDs[0]).IsLatest != 0 {
		t.Fatal("revision did not advance the original head")
	}
	if _, err := s.Revision(ctx, 1, updated.IDs[0]); err != nil {
		t.Fatal("original owner lost revision rights after an editor upload")
	}
}

type failingStorage struct {
	writableStorage
	failAt, calls int
	deleted       []string
}

func (s *failingStorage) Upload(ctx context.Context, key string, input io.Reader, size int64, contentType string) error {
	s.calls++
	if s.calls == s.failAt {
		return errors.New("object store unavailable")
	}
	return s.writableStorage.Upload(ctx, key, input, size, contentType)
}

func (s *failingStorage) Delete(ctx context.Context, key string) error {
	s.deleted = append(s.deleted, key)
	return s.writableStorage.Delete(ctx, key)
}

func TestFailedUploadOrCommitRetainsPreviousRevision(t *testing.T) {
	s, db := examsService(t)
	base := s.storage.(writableStorage)
	input := submission(t, db)
	input.RevisionOf = testPublicID(t, db, "documents", "101")
	for _, mode := range []string{"storage", "database"} {
		t.Run(mode, func(t *testing.T) {
			storage := &failingStorage{writableStorage: base}
			s.storage = storage
			if mode == "storage" {
				storage.failAt = 1
			} else {
				execFixture(t, db, `CREATE TRIGGER fail_archive BEFORE INSERT ON archive BEGIN SELECT RAISE(FAIL,'forced write failure'); END`)
			}
			if _, err := s.SaveDraft(t.Context(), 1, input); err == nil {
				t.Fatal("failure not reported")
			}
			var count, latest int
			if err := db.QueryRow(`SELECT COUNT(*) FROM archive`).Scan(&count); err != nil || count != 4 {
				t.Fatal("failed batch committed partial records")
			}
			if err := db.QueryRow(`SELECT is_latest FROM archive WHERE id=101`).Scan(&latest); err != nil || latest != 1 {
				t.Fatal("failed revision removed current file")
			}
			if len(storage.deleted) != storage.calls {
				t.Fatal("uncommitted objects not cleaned up")
			}
			for _, key := range storage.deleted {
				if object, err := storage.GetObject(t.Context(), key); err == nil {
					object.Close()
					t.Fatal("orphaned upload remains")
				}
			}
		})
	}
}

func TestUploadValidationDoesNotWriteObjects(t *testing.T) {
	s, db := examsService(t)
	storage := &failingStorage{writableStorage: s.storage.(writableStorage)}
	s.storage = storage
	for index, change := range []func(*SubmissionDraft){
		func(s *SubmissionDraft) { s.Version = "missing" },
		func(s *SubmissionDraft) { s.ModuleID = "999" },
		func(s *SubmissionDraft) { s.Documents[0] = []byte("not a PDF") },
		func(s *SubmissionDraft) { s.Documents[0] = make([]byte, 8<<20+1) },
		func(s *SubmissionDraft) { s.Date = "not a date" },
		func(s *SubmissionDraft) { s.Documents = append(s.Documents, s.Documents[0]) },
	} {
		input := submission(t, db)
		change(&input)
		_, err := s.SaveDraft(t.Context(), 1, input)
		var fields ValidationErrors
		if !errors.As(err, &fields) || storage.calls != 0 {
			t.Fatalf("invalid input %d wrote storage: %v", index, err)
		}
	}
}
