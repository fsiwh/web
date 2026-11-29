package model

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fachschaftinformatik/web/internal/config"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/testobjects"
	"github.com/fachschaftinformatik/web/storage"
)

func examsService(t *testing.T) (*Exams, *sql.DB) {
	t.Helper()
	db, err := database.OpenContext(t.Context(), testdb.Path(t))
	mustSucceed(t, err)
	t.Cleanup(func() { db.Close() })
	execFixture(t, db, `
INSERT INTO programs (id,name) VALUES (1,'Informatik (B. Sc.)'),(2,'Informatik (M. Sc.)');
INSERT INTO versions (program_id,name) VALUES (1,'2017'),(1,'2023'),(2,'2023');
INSERT INTO modules (id,program_id,name,alias) VALUES (10,1,'Datenbanken','SQL'),(11,2,'Datenbanken II',NULL),(12,1,'Ohne Upload',NULL);
INSERT INTO users (id,email,name,password,active,verified) VALUES (1,'archive@council.example.invalid','Person','unused',1,1);
INSERT INTO exams (id,group_id,user_id,module_id,version,exam_date,is_latest,access_key,mime_type,nbytes,checksum) VALUES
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
	return NewExams(db, storage), db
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

func TestPersistentDownloadsRetainHistoricalKeysAndCheckMetadata(t *testing.T) {
	s, db := examsService(t)
	if got := downloadedExam(t, s, 1, testPublicID(t, db, "documents", "100")); got != "%PDF-" {
		t.Fatal("historical revision or V1 object key lost")
	}
	execFixture(t, db, `UPDATE exams SET nbytes=100 WHERE id=101`)
	expectOpenError(t, s, ErrStorage, 1, testPublicID(t, db, "documents", "101"))
	execFixture(t, db, `UPDATE exams SET deleted_at='2026-01-01T00:00:00Z' WHERE id=100`)
	for _, value := range []string{testPublicID(t, db, "documents", "100"), "999", "../100", "0"} {
		expectOpenError(t, s, ErrNotFound, 1, value)
	}
}

func mustValue[T any](value T, err error) func(*testing.T) T {
	return func(t *testing.T) T {
		t.Helper()
		mustSucceed(t, err)
		return value
	}
}

func must(t *testing.T) func(any, error) {
	t.Helper()
	return func(_ any, err error) {
		t.Helper()
		mustSucceed(t, err)
	}
}

func saveDraft(t *testing.T, ctx context.Context, s *Exams, owner int64, input SubmissionDraft) UploadResult {
	t.Helper()
	saved, err := s.SaveDraft(ctx, owner, input)
	mustSucceed(t, err)
	return saved
}

func pendingDraft(t *testing.T, ctx context.Context, s *Exams, owner int64, input SubmissionDraft) UploadResult {
	t.Helper()
	saved := saveDraft(t, ctx, s, owner, input)
	mustSucceed(t, s.Submit(ctx, owner, saved.SubmissionID))
	return saved
}

func reviewedSubmission(t *testing.T, ctx context.Context, s *Exams, id string) Submission {
	t.Helper()
	current, err := s.Submission(ctx, 2, id, true)
	mustSucceed(t, err)
	return current
}

func loadCatalog(t *testing.T, s *Exams) Catalog {
	t.Helper()
	catalog, _, err := s.CatalogPage(t.Context(), ExamFilter{}, 1, 100)
	mustSucceed(t, err)
	return catalog
}

func expectReadable(t *testing.T, s *Exams, reader int64, id string) {
	t.Helper()
	object, err := s.Open(t.Context(), reader, id)
	mustSucceed(t, err)
	mustSucceed(t, object.Close())
}

func storedExam(t *testing.T, db *sql.DB, id string) database.Exam {
	t.Helper()
	internal, err := resolveIntID(t.Context(), db, "documents", id)
	mustSucceed(t, err)
	entry, err := database.New(db).GetExam(t.Context(), internal)
	mustSucceed(t, err)
	return entry
}

func revisionHead(t *testing.T, db *sql.DB, groupID int64) int64 {
	t.Helper()
	entry, err := database.New(db).GetLatestExamByGroup(t.Context(), groupID)
	mustSucceed(t, err)
	return entry.ID
}

func downloadedExam(t *testing.T, s *Exams, reader int64, id string) string {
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

func expectOpenError(t *testing.T, s *Exams, want error, reader int64, id string) {
	t.Helper()
	object, err := s.Open(t.Context(), reader, id)
	if object != nil {
		object.Close()
	}
	expectError(t, "open document "+id, want, err)
}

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
	expectReadable(t, NewExams(db, s.storage), 1, first.IDs[0])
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
				execFixture(t, db, `CREATE TRIGGER fail_archive BEFORE INSERT ON exams BEGIN SELECT RAISE(FAIL,'forced write failure'); END`)
			}
			if _, err := s.SaveDraft(t.Context(), 1, input); err == nil {
				t.Fatal("failure not reported")
			}
			var count, latest int
			if err := db.QueryRow(`SELECT COUNT(*) FROM exams`).Scan(&count); err != nil || count != 4 {
				t.Fatal("failed batch committed partial records")
			}
			if err := db.QueryRow(`SELECT is_latest FROM exams WHERE id=101`).Scan(&latest); err != nil || latest != 1 {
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

func TestReviewVersionRejectsEditedContent(t *testing.T) {
	for _, edit := range []string{"PDF", "metadata"} {
		t.Run(edit, func(t *testing.T) {
			s, db := reviewService(t)
			ctx := t.Context()
			input := submission(t, db)
			input.RevisionOf = testPublicID(t, db, "documents", "101")
			saved := pendingDraft(t, ctx, s, 1, input)
			viewed := reviewedSubmission(t, ctx, s, saved.SubmissionID)
			input.SubmissionID = saved.SubmissionID
			input.Documents = nil
			if edit == "PDF" {
				input.Documents = [][]byte{[]byte("%PDF-1.7\nreplacement\n%%EOF")}
			} else {
				input.Comment = "Corrected metadata"
			}
			must(t)(s.EditSubmission(ctx, 2, input, viewed.EditToken))
			updated := reviewedSubmission(t, ctx, s, saved.SubmissionID)
			for _, token := range []string{"", viewed.EditToken} {
				for _, approve := range []bool{true, false} {
					expectError(t, "stale review", ErrConflict, s.ReviewVersion(ctx, 2, saved.SubmissionID, approve, token))
				}
			}
			current, err := s.Submission(ctx, 2, saved.SubmissionID, true)
			if err != nil || current.EditToken != updated.EditToken || current.Status != Pending || current.ReviewedAt != nil {
				t.Fatal("stale review changed content or moderation state")
			}
			var latest int
			if err := db.QueryRow("SELECT is_latest FROM exams WHERE id=101").Scan(&latest); err != nil || latest != 1 {
				t.Fatal("stale review displaced the published revision")
			}
			expectOpenError(t, s, ErrNotFound, 3, saved.IDs[0])
			if err := s.ReviewVersion(ctx, 2, saved.SubmissionID, true, updated.EditToken); err != nil {
				t.Fatal("freshly inspected content could not be approved:", err)
			}
		})
	}
}

func TestReviewVersionRejectsInterveningDecision(t *testing.T) {
	for _, approve := range []bool{true, false} {
		t.Run(map[bool]string{true: "approved", false: "rejected"}[approve], func(t *testing.T) {
			s, db := reviewService(t)
			ctx := t.Context()
			saved := pendingDraft(t, ctx, s, 1, submission(t, db))
			viewed := reviewedSubmission(t, ctx, s, saved.SubmissionID)
			mustSucceed(t, s.ReviewVersion(ctx, 2, saved.SubmissionID, approve, viewed.EditToken))
			decided := reviewedSubmission(t, ctx, s, saved.SubmissionID)
			for _, decision := range []bool{!approve, approve} {
				expectError(t, "stale decision", ErrConflict, s.ReviewVersion(ctx, 2, saved.SubmissionID, decision, viewed.EditToken))
			}
			current, err := s.Submission(ctx, 2, saved.SubmissionID, true)
			if err != nil || current.EditToken != decided.EditToken {
				t.Fatal("stale decision changed moderation or publication state")
			}
			if (storedExam(t, db, saved.IDs[0]).IsLatest == 1) != approve {
				t.Fatal("stale decision changed public availability")
			}
			if err := s.ReviewVersion(ctx, 2, saved.SubmissionID, !approve, decided.EditToken); err != nil {
				t.Fatal("freshly inspected decision could not be reversed:", err)
			}
		})
	}
}

func TestReviewVersionConcurrentDecisions(t *testing.T) {
	s, db := reviewService(t)
	ctx := t.Context()
	saved := pendingDraft(t, ctx, s, 1, submission(t, db))
	viewed := reviewedSubmission(t, ctx, s, saved.SubmissionID)
	type result struct {
		approve bool
		err     error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, approve := range []bool{true, false} {
		go func(approve bool) {
			<-start
			results <- result{approve, s.ReviewVersion(ctx, 2, saved.SubmissionID, approve, viewed.EditToken)}
		}(approve)
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !errors.Is(second.err, ErrConflict) {
		t.Fatalf("expected one successful decision and one conflict, got %v and %v", first.err, second.err)
	}
	current := reviewedSubmission(t, ctx, s, saved.SubmissionID)
	want := Rejected
	if first.approve {
		want = Approved
	}
	if current.Status != want {
		t.Fatal("losing concurrent decision overwrote the winning decision")
	}
	if (storedExam(t, db, saved.IDs[0]).IsLatest == 1) != first.approve {
		t.Fatal("losing concurrent decision changed publication state")
	}
}

func TestReversedRevisionRestoresPredecessorAndProtectsNewerHead(t *testing.T) {
	s, db := reviewService(t)
	ctx := t.Context()
	input := submission(t, db)
	input.RevisionOf = testPublicID(t, db, "documents", "101")
	first := pendingDraft(t, ctx, s, 1, input)
	stale := pendingDraft(t, ctx, s, 1, input)
	if revisionHead(t, db, 100) != 101 {
		t.Fatal("pending revisions displaced the published head")
	}
	mustSucceed(t, s.Review(ctx, 2, first.SubmissionID, true))
	expectError(t, "stale sibling approval", ErrConflict, s.Review(ctx, 2, stale.SubmissionID, true))
	mustSucceed(t, s.Review(ctx, 2, stale.SubmissionID, false))
	if got := mustValue(s.Submission(ctx, 1, stale.SubmissionID, false))(t); got.Status != Rejected || revisionHead(t, db, 100) != storedExam(t, db, first.IDs[0]).ID {
		t.Fatal("rejecting a stale sibling changed the published head or hid owner status")
	}
	expectOpenError(t, s, ErrNotFound, 3, stale.IDs[0])
	for _, approve := range []bool{false, true} {
		mustSucceed(t, s.Review(ctx, 2, first.SubmissionID, approve))
		head, want := revisionHead(t, db, 100), int64(101)
		if approve {
			want = storedExam(t, db, first.IDs[0]).ID
		}
		if head != want {
			t.Fatalf("head %d, want %d", head, want)
		}
	}
	input.RevisionOf = first.IDs[0]
	input.Documents = [][]byte{[]byte("%PDF-1.7\nnewer revision\n%%EOF")}
	second := pendingDraft(t, ctx, s, 1, input)
	mustSucceed(t, s.Review(ctx, 2, second.SubmissionID, true))
	historical := input
	historical.SubmissionID, historical.Documents = first.SubmissionID, nil
	current := reviewedSubmission(t, ctx, s, first.SubmissionID)
	if _, err := s.EditSubmission(ctx, 2, historical, current.EditToken); !errors.Is(err, ErrConflict) {
		t.Fatalf("edited superseded revision with current token: %v", err)
	}
	mustSucceed(t, s.Review(ctx, 2, first.SubmissionID, false))
	expectError(t, "old approval displaced newer revision", ErrConflict, s.Review(ctx, 2, first.SubmissionID, true))
	if storedExam(t, db, second.IDs[0]).IsLatest != 1 {
		t.Fatal("reversal of historical review displaced current revision")
	}
	mustSucceed(t, s.Review(ctx, 2, second.SubmissionID, false))
	if revisionHead(t, db, 100) != 101 {
		t.Fatal("rejection restored an unapproved predecessor")
	}
}

func TestReviewFailureRollsBackPublication(t *testing.T) {
	for _, tc := range []struct {
		name, trigger string
		before        Status
		approve       bool
	}{
		{"approval", `CREATE TRIGGER fail_review BEFORE UPDATE OF status ON submissions WHEN NEW.status='approved' BEGIN SELECT RAISE(FAIL,'forced review failure'); END`, Pending, true},
		{"rejection", `CREATE TRIGGER fail_reject BEFORE UPDATE OF status ON submissions WHEN NEW.status='rejected' BEGIN SELECT RAISE(FAIL,'forced review failure'); END`, Approved, false},
		{"decision outbox", `CREATE TRIGGER fail_decision_mail BEFORE INSERT ON jobs WHEN NEW.kind='mail' AND json_extract(NEW.payload,'$.type')='exam_decision' BEGIN SELECT RAISE(FAIL,'outbox unavailable'); END`, Pending, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, db := reviewService(t)
			ctx := t.Context()
			input := submission(t, db)
			input.RevisionOf = testPublicID(t, db, "documents", "101")
			saved := pendingDraft(t, ctx, s, 1, input)
			if tc.before == Approved {
				mustSucceed(t, s.Review(ctx, 2, saved.SubmissionID, true))
			}
			execFixture(t, db, tc.trigger)
			if err := s.Review(ctx, 2, saved.SubmissionID, tc.approve); err == nil {
				t.Fatal("failed review reported success")
			}
			if current := reviewedSubmission(t, ctx, s, saved.SubmissionID); current.Status != tc.before {
				t.Fatalf("failed review changed status to %s, want %s", current.Status, tc.before)
			}
			if old, revision := storedExam(t, db, input.RevisionOf), storedExam(t, db, saved.IDs[0]); (old.IsLatest == 1) != tc.approve || (revision.IsLatest == 1) == tc.approve {
				t.Fatalf("failed review changed publication: previous=%d revision=%d", old.IsLatest, revision.IsLatest)
			}
		})
	}
}

func TestMergedApplicabilityCanBeRejectedAndConfirmedAgain(t *testing.T) {
	s, db := reviewService(t)
	ctx := t.Context()
	input := submission(t, db)
	first := pendingDraft(t, ctx, s, 1, input)
	mustSucceed(t, s.Review(ctx, 2, first.SubmissionID, true))
	input.Assignments = []Assignment{{ModuleID: testPublicID(t, db, "modules", "11"), Version: "2023"}}
	second := pendingDraft(t, ctx, s, 1, input)
	before := len(loadCatalog(t, s).Documents())
	for _, approve := range []bool{true, false, true} {
		mustSucceed(t, s.Review(ctx, 2, second.SubmissionID, approve))
		base := storedExam(t, db, first.IDs[0])
		head, want := revisionHead(t, db, base.GroupID), base.ID
		if approve {
			want = storedExam(t, db, second.IDs[0]).ID
		}
		if head != want {
			t.Fatalf("merged head %d, want %d", head, want)
		}
	}
	if current := reviewedSubmission(t, ctx, s, second.SubmissionID); len(current.Assignments) != 2 || len(loadCatalog(t, s).Documents()) != before {
		t.Fatal("merge lost existing applicability or duplicated a logical document")
	}
	var cycles int
	if storedExam(t, db, second.IDs[0]).EditVersion != 2 {
		t.Fatal("review reversals changed revision numbering")
	}
	if err := db.QueryRow("SELECT count(*) FROM exam_group_aliases WHERE group_id=canonical_group_id").Scan(&cycles); err != nil || cycles != 0 {
		t.Fatal("reapproval created a cyclic alias")
	}
}

type pausedExamStorage struct {
	writableStorage
	stage            string
	started, release chan struct{}
}

func (s *pausedExamStorage) wait(ctx context.Context) error {
	close(s.started)
	select {
	case <-s.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *pausedExamStorage) Upload(ctx context.Context, key string, input io.Reader, size int64, mime string) error {
	if err := s.writableStorage.Upload(ctx, key, input, size, mime); err != nil {
		return err
	}
	if s.stage == "upload" {
		return s.wait(ctx)
	}
	return nil
}

func (s *pausedExamStorage) GetObject(ctx context.Context, key string) (*storage.Object, error) {
	object, err := s.writableStorage.GetObject(ctx, key)
	if err == nil && s.stage == "read" {
		object.ReadCloser = &pausedExamReader{ReadCloser: object.ReadCloser, wait: func() error { return s.wait(ctx) }}
	}
	return object, err
}

func (s *pausedExamStorage) Delete(ctx context.Context, key string) error {
	if s.stage == "delete" {
		if err := s.wait(ctx); err != nil {
			return err
		}
	}
	return s.writableStorage.Delete(ctx, key)
}

type pausedExamReader struct {
	io.ReadCloser
	wait func() error
}

func (r *pausedExamReader) Read(p []byte) (int, error) {
	if r.wait != nil {
		wait := r.wait
		r.wait = nil
		if err := wait(); err != nil {
			return 0, err
		}
	}
	return r.ReadCloser.Read(p)
}

func TestSlowExamStorageAllowsDatabaseWorkAndRechecksState(t *testing.T) {
	for _, operation := range []string{"save", "edit", "open", "cleanup", "reuse"} {
		t.Run(operation, func(t *testing.T) {
			s, db := reviewService(t)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			input := submission(t, db)
			saved := pendingDraft(t, ctx, s, 1, input)
			current := reviewedSubmission(t, ctx, s, saved.SubmissionID)
			base := s.storage.(writableStorage)
			paused := &pausedExamStorage{writableStorage: base, started: make(chan struct{}), release: make(chan struct{})}
			s.storage = paused
			if operation == "save" || operation == "edit" {
				paused.stage = "upload"
				input.Documents = [][]byte{[]byte("%PDF-1.7\nreplacement\n%%EOF")}
			} else if operation == "cleanup" {
				paused.stage = "delete"
				execFixture(t, db, `INSERT INTO jobs(kind,dedupe_key,payload) VALUES('delete_blob','blob:obsolete','{"key":"obsolete"}')`)
			} else {
				paused.stage = "read"
			}
			if operation == "edit" {
				input.SubmissionID = saved.SubmissionID
			}
			finished := make(chan error, 1)
			go func() {
				switch operation {
				case "save", "reuse":
					_, err := s.SaveDraft(ctx, 1, input)
					finished <- err
				case "edit":
					_, err := s.EditSubmission(ctx, 2, input, current.EditToken)
					finished <- err
				case "open":
					object, err := s.Open(ctx, 1, saved.IDs[0])
					if object != nil {
						object.Close()
					}
					finished <- err
				case "cleanup":
					finished <- s.CleanupBlobs(ctx)
				}
			}()
			select {
			case <-paused.started:
			case err := <-finished:
				t.Fatalf("operation failed before reaching storage: %v", err)
			case <-ctx.Done():
				t.Fatal("operation never reached storage")
			}
			probe, stop := context.WithTimeout(context.Background(), time.Second)
			_, probeErr := db.ExecContext(probe, "UPDATE users SET name=name WHERE id=1")
			stop()
			if probeErr != nil {
				t.Fatal("slow storage retained SQL pool or writer lock", probeErr)
			}
			want := ErrForbidden
			switch operation {
			case "save", "open":
				must(t)(db.ExecContext(ctx, "UPDATE users SET active=0 WHERE id=1"))
			case "edit":
				mustSucceed(t, NewExams(db, base).Review(ctx, 2, saved.SubmissionID, true))
				want = ErrConflict
			case "reuse":
				replacement := submission(t, db)
				replacement.SubmissionID = saved.SubmissionID
				replacement.Documents = [][]byte{[]byte("%PDF-1.7\nnew target\n%%EOF")}
				must(t)(NewExams(db, base).EditSubmission(ctx, 2, replacement, current.EditToken))
				want = ErrConflict
			case "cleanup":
				cancel()
				want = context.Canceled
			}
			close(paused.release)
			select {
			case err := <-finished:
				if !errors.Is(err, want) {
					t.Fatalf("state change during storage was ignored: %v, want %v", err, want)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("operation did not release database")
			}
			var count int
			if err := db.QueryRow("SELECT count(*) FROM submissions").Scan(&count); err != nil || count != 1 {
				t.Fatal("stale operation created a submission", count, err)
			}
			if operation == "cleanup" {
				if err := db.QueryRow(`SELECT count(*) FROM jobs WHERE kind='delete_blob' AND json_extract(payload,'$.key')='obsolete'`).Scan(&count); err != nil || count != 1 {
					t.Fatal("cancelled cleanup lost retry", count, err)
				}
			}
		})
	}
}

func TestS3DraftAuthorizationBeforeObjectAccess(t *testing.T) {
	s, db := reviewService(t)
	var requests atomic.Int32
	var corrupt atomic.Bool
	const pdf = "%PDF-1.7\nfirst\n%%EOF"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !strings.HasPrefix(r.URL.Path, "/private-exams/archive/objects/") {
			t.Errorf("unexpected storage target: %s", r.URL)
		}
		switch r.Method {
		case "PUT":
			body, _ := io.ReadAll(r.Body)
			if string(body) != pdf || r.Header.Get("Content-Type") != "application/pdf" || r.Header.Get("X-Amz-Acl") != "" {
				t.Error("invalid PDF upload or ACL")
			}
			w.Header().Set("ETag", `"pdf"`)
		case "GET":
			// The HTTP handler fixes the MIME type independently of S3 metadata.
			w.Header().Set("Content-Type", "text/html")
			if corrupt.Load() {
				io.WriteString(w, strings.Replace(pdf, "first", "wrong", 1))
			} else {
				io.WriteString(w, pdf)
			}
		default:
			t.Errorf("unexpected storage operation: %s", r.Method)
		}
	}))
	defer server.Close()
	objects, err := storage.NewS3(&config.Config{
		S3Endpoint: strings.TrimPrefix(server.URL, "http://"), S3Bucket: "private-exams",
		S3AccessKey: "test", S3SecretKey: "test-secret",
	})
	mustSucceed(t, err)
	s.storage = objects
	ctx := t.Context()
	input := submission(t, db)
	result := saveDraft(t, ctx, s, 1, input)
	before := requests.Load()
	for _, user := range []int64{0, 2, 3, 999} {
		if object, err := s.Open(ctx, user, result.IDs[0]); err == nil {
			object.Close()
			t.Errorf("user %d read another user's draft", user)
		}
	}
	input.SubmissionID = result.SubmissionID
	if _, err := s.SaveDraft(ctx, 3, input); err == nil {
		t.Error("another user overwrote draft")
	}
	if requests.Load() != before {
		t.Fatal("unauthorized operation reached S3")
	}
	expectReadable(t, s, 1, result.IDs[0])
	mustSucceed(t, s.Submit(ctx, 1, result.SubmissionID))
	before = requests.Load()
	expectOpenError(t, s, ErrNotFound, 3, result.IDs[0])
	for _, user := range []int64{1, 3} {
		for _, approve := range []bool{true, false} {
			expectError(t, "ordinary user changed moderation", ErrForbidden, s.Review(ctx, user, result.SubmissionID, approve))
		}
	}
	if requests.Load() != before {
		t.Fatal("unauthorized pending operation reached S3")
	}
	mustSucceed(t, s.Review(ctx, 2, result.SubmissionID, true))
	expectReadable(t, s, 3, result.IDs[0])
	corrupt.Store(true)
	expectOpenError(t, s, ErrStorage, 3, result.IDs[0])
	corrupt.Store(false)
	execFixture(t, db, `UPDATE users SET active=0 WHERE id=3`)
	before = requests.Load()
	if _, err := s.Open(ctx, 3, result.IDs[0]); !errors.Is(err, ErrForbidden) || requests.Load() != before {
		t.Fatal("deactivated reader retained S3 access")
	}
}

type submissionMailRecorder struct {
	to, name, id string
	calls        int
	err          error
}

func (m *submissionMailRecorder) SendSubmissionEmail(to, name, id string) error {
	m.to, m.name, m.id = to, name, id
	m.calls++
	return m.err
}

func TestSubmissionMailOptInAndRetry(t *testing.T) {
	s, db := reviewService(t)
	ctx := t.Context()
	if enabled, permitted, err := s.SubmissionMailPreference(ctx, 2); err != nil || enabled || !permitted {
		t.Fatalf("reviewer default preference: %v %v %v", enabled, permitted, err)
	}
	expectError(t, "ordinary account subscribed to private submissions", ErrForbidden, s.SaveSubmissionMailPreference(ctx, 3, true))
	mustSucceed(t, s.SaveSubmissionMailPreference(ctx, 2, true))
	execFixture(t, db, `INSERT INTO mail_subs(user_id) VALUES(3)`)
	draft := saveDraft(t, ctx, s, 1, submission(t, db))
	mailer := &submissionMailRecorder{}
	if err := s.DeliverSubmissionMail(ctx, mailer); err != nil || mailer.calls != 0 {
		t.Fatal("draft sent a notification", err)
	}
	for range 2 {
		mustSucceed(t, s.Submit(ctx, 1, draft.SubmissionID))
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM jobs WHERE kind='mail' AND json_extract(payload,'$.type')='exam_review'`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("submission replay or recipient filtering queued %d messages: %v", count, err)
	}
	checkMailRetry(t, mailer, func() error { return s.DeliverSubmissionMail(ctx, mailer) }, func() {
		execFixture(t, db, `UPDATE users SET email='reviewer@portal.example.invalid' WHERE id=2`)
	}, "reviewer@portal.example.invalid", "Reviewer", draft.SubmissionID)
}

func TestSubmissionAndNotificationQueueCommitTogether(t *testing.T) {
	s, db := reviewService(t)
	ctx := t.Context()
	mustSucceed(t, s.SaveSubmissionMailPreference(ctx, 2, true))
	draft := saveDraft(t, ctx, s, 1, submission(t, db))
	execFixture(t, db, `CREATE TRIGGER fail_submission_mail BEFORE INSERT ON jobs WHEN NEW.kind='mail' AND json_extract(NEW.payload,'$.type')='exam_review' BEGIN SELECT RAISE(FAIL,'outbox unavailable'); END`)
	if err := s.Submit(ctx, 1, draft.SubmissionID); err == nil {
		t.Fatal("submission succeeded without its notification")
	}
	current, err := s.Submission(ctx, 1, draft.SubmissionID, false)
	if err != nil || current.Status != Draft || current.SubmittedAt != nil {
		t.Fatal("failed notification did not roll back submission", current.Status, err)
	}
}

func TestSubmissionMailDropsNoLongerEligibleMessages(t *testing.T) {
	for _, change := range []string{
		`UPDATE users SET role='user' WHERE id=2`,
		`UPDATE users SET active=0 WHERE id=2`,
		`UPDATE users SET verified=0 WHERE id=2`,
		`UPDATE users SET deleted_at='2026-10-18T00:00:00Z' WHERE id=2`,
		`UPDATE submissions SET status='approved'`,
		"unsubscribe",
	} {
		t.Run(change, func(t *testing.T) {
			s, db := reviewService(t)
			ctx := t.Context()
			mustSucceed(t, s.SaveSubmissionMailPreference(ctx, 2, true))
			pendingDraft(t, ctx, s, 1, submission(t, db))
			if change == "unsubscribe" {
				mustSucceed(t, s.SaveSubmissionMailPreference(ctx, 2, false))
			} else {
				execFixture(t, db, change)
			}
			mailer := &submissionMailRecorder{}
			if err := s.DeliverSubmissionMail(ctx, mailer); err != nil || mailer.calls != 0 {
				t.Fatal("ineligible recipient received a notification", err)
			}
			var count int
			if err := db.QueryRow(`SELECT count(*) FROM jobs WHERE kind='mail' AND json_extract(payload,'$.type')='exam_review'`).Scan(&count); err != nil || count != 0 {
				t.Fatal("ineligible message was not removed", err)
			}
		})
	}
}

func checkMailRetry(t *testing.T, mailer *submissionMailRecorder, deliver func() error, updateRecipient func(), to, name, id string) {
	t.Helper()
	mailer.err = errors.New("SMTP unavailable")
	expectError(t, "deliver with SMTP unavailable", mailer.err, deliver())
	if mailer.calls != 1 {
		t.Fatalf("initial attempts: got %d, want 1", mailer.calls)
	}
	updateRecipient()
	mailer.err = nil
	mustSucceed(t, deliver())
	if mailer.calls != 2 || mailer.to != to || mailer.name != name || mailer.id != id {
		t.Fatalf("retry did not use current recipient and public submission ID: %+v", mailer)
	}
	if err := deliver(); err != nil || mailer.calls != 2 {
		t.Fatalf("delivered mail repeated: %d attempts, %v", mailer.calls, err)
	}
}
