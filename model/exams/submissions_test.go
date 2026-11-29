package exams

import (
	"database/sql"
	"errors"
	"testing"
)

func reviewService(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	s, db := examsService(t)
	execFixture(t, db, `INSERT INTO users(id,email,name,password,role,active,verified) VALUES (2,'reviewer@council.example.invalid','Reviewer','unused','editor',1,1),(3,'reader@council.example.invalid','Reader','unused','user',1,1)`)
	seedPublicIDs(t, db, "users", "2", "3")
	return s, db
}

func TestDraftPrivacySubmissionAndConfirmation(t *testing.T) {
	s, db := reviewService(t)
	ctx := t.Context()
	input := submission(t, db)
	result := saveDraft(t, ctx, s, 1, input)
	for _, userID := range []int64{2, 3} {
		if _, err := s.Submission(ctx, userID, result.SubmissionID, false); !errors.Is(err, ErrNotFound) {
			t.Fatal("draft submission exposed to another account")
		}
	}
	expectError(t, "reviewed an unsubmitted draft", ErrConflict, s.Review(ctx, 2, result.SubmissionID, true))
	if _, err := s.Submission(ctx, 2, result.SubmissionID, true); !errors.Is(err, ErrNotFound) {
		t.Fatal("reviewer accessed an owner-only draft")
	}
	expectError(t, "another account submitted the draft", ErrNotFound, s.Submit(ctx, 3, result.SubmissionID))
	input.SubmissionID = result.SubmissionID
	input.Documents = nil
	input.Comment = "Geprüfte Angaben"
	saveDraft(t, ctx, s, 1, input)
	current, err := s.Submission(ctx, 1, result.SubmissionID, false)
	if err != nil || len(current.Documents) != 1 || current.Documents[0].ID != result.IDs[0] || current.Comment != input.Comment {
		t.Fatal("editing metadata did not retain PDFs")
	}
	mustSucceed(t, s.Submit(ctx, 1, result.SubmissionID))
	if _, err := s.SaveDraft(ctx, 1, input); !errors.Is(err, ErrConflict) {
		t.Fatal("submitted submission remained editable")
	}
	expectReadable(t, s, 2, result.IDs[0])
	if len(loadCatalog(t, s).FindExams(Filter{})) != 3 {
		t.Fatal("pending files appeared in public catalogue")
	}
	for _, status := range []Status{Rejected, Approved, Approved, Rejected, Rejected, Approved} {
		approved := status == Approved
		mustSucceed(t, s.Review(ctx, 2, result.SubmissionID, approved))
		if current, err := s.Submission(ctx, 1, result.SubmissionID, false); err != nil || current.Status != status {
			t.Fatalf("owner sees status %s, want %s: %v", current.Status, status, err)
		}
		wantCount := 3
		if approved {
			wantCount++
			expectReadable(t, s, 3, result.IDs[0])
		} else {
			expectOpenError(t, s, ErrNotFound, 3, result.IDs[0])
		}
		if len(loadCatalog(t, s).FindExams(Filter{})) != wantCount || (storedExam(t, db, result.IDs[0]).IsLatest == 1) != approved {
			t.Fatalf("publication disagrees with %s", status)
		}
	}
	var reviewer int64
	if err := db.QueryRow(`SELECT reviewed_by FROM archive_requests WHERE id=? AND status='approved' AND reviewed_at IS NOT NULL`, testInternalID(t, db, "submissions", result.SubmissionID)).Scan(&reviewer); err != nil || reviewer != 2 {
		t.Fatal("confirmation actor or status not recorded")
	}
}

func TestPendingRevisionRetainsApprovedFileAndRejectsStaleApproval(t *testing.T) {
	s, db := reviewService(t)
	ctx := t.Context()
	input := submission(t, db)
	input.RevisionOf = testPublicID(t, db, "documents", "101")

	first := pendingDraft(t, ctx, s, 1, input)
	second := pendingDraft(t, ctx, s, 1, input)
	var latest int
	if err := db.QueryRow(`SELECT is_latest FROM archive WHERE id=101`).Scan(&latest); err != nil || latest != 1 {
		t.Fatal("pending revision displaced confirmed file")
	}
	mustSucceed(t, s.Review(ctx, 2, first.SubmissionID, true))
	expectError(t, "stale revision replaced a more recently confirmed file", ErrConflict, s.Review(ctx, 2, second.SubmissionID, true))
	mustSucceed(t, s.Review(ctx, 2, second.SubmissionID, false))
	current, err := s.Submission(ctx, 1, second.SubmissionID, false)
	if err != nil || current.Status != Rejected {
		t.Fatal("rejection status not visible to owner")
	}
	expectOpenError(t, s, ErrNotFound, 3, second.IDs[0])
	if err := db.QueryRow(`SELECT is_latest FROM archive WHERE id=?`, testInternalID(t, db, "documents", first.IDs[0])).Scan(&latest); err != nil || latest != 1 {
		t.Fatal("rejection displaced the approved revision")
	}
}
