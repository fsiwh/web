package exams

import (
	"errors"
	"testing"
)

func TestReviewerEditsPreserveOwnershipStatusAndDownloadID(t *testing.T) {
	for _, status := range []Status{Pending, Approved, Rejected} {
		t.Run(string(status), func(t *testing.T) {
			s, db := reviewService(t)
			ctx := t.Context()
			input := submission(t, db)
			saved := pendingDraft(t, ctx, s, 1, input)
			viewed := reviewedSubmission(t, ctx, s, saved.SubmissionID)
			if status != Pending {
				mustSucceed(t, s.Review(ctx, 2, saved.SubmissionID, status == Approved))
			}
			current := reviewedSubmission(t, ctx, s, saved.SubmissionID)
			input.SubmissionID = saved.SubmissionID
			input.Comment = "Redaktionelle Korrektur"
			input.Date = "2026-03-27"
			input.Assignments = []Assignment{{ModuleID: testPublicID(t, db, "modules", "11"), Version: "2023"}}
			input.Documents = [][]byte{[]byte("%PDF-1.7\ncorrected PDF\n%%EOF")}
			for _, user := range []int64{1, 3} {
				if _, err := s.EditSubmission(ctx, user, input, current.EditToken); !errors.Is(err, ErrForbidden) {
					t.Fatal("non-reviewer edited a submission")
				}
			}
			if status != Pending {
				if _, err := s.EditSubmission(ctx, 2, input, viewed.EditToken); !errors.Is(err, ErrConflict) {
					t.Fatalf("edit ignored intervening %s decision: %v", status, err)
				}
			}
			result, err := s.EditSubmission(ctx, 2, input, current.EditToken)
			mustSucceed(t, err)
			if len(result.IDs) != 1 || result.IDs[0] != saved.IDs[0] {
				t.Fatal("edit changed stable download ID")
			}
			updated := reviewedSubmission(t, ctx, s, saved.SubmissionID)
			if updated.UserID != 1 || updated.Status != status || updated.Comment != input.Comment || updated.Date != input.Date || updated.Assignments[0].ModuleID != testPublicID(t, db, "modules", "11") {
				t.Fatal("edit lost ownership, status or corrected metadata")
			}
			if got := downloadedExam(t, s, 2, saved.IDs[0]); got != string(input.Documents[0]) {
				t.Fatal("stable download did not return corrected content")
			}
			if status == Approved {
				expectReadable(t, s, 3, saved.IDs[0])
			} else {
				expectOpenError(t, s, ErrNotFound, 3, saved.IDs[0])
			}
			if _, err := s.EditSubmission(ctx, 2, input, current.EditToken); !errors.Is(err, ErrConflict) {
				t.Fatal("stale edit overwrote a correction")
			}
			input.Documents = nil
			input.Comment = "Nur Metadaten"
			must(t)(s.EditSubmission(ctx, 2, input, updated.EditToken))
			if storedExam(t, db, saved.IDs[0]).UserID != 1 {
				t.Fatal("reviewer became the uploader")
			}
		})
	}
}

func TestReviewerEditFailureRetainsFileAndMetadata(t *testing.T) {
	s, db := reviewService(t)
	ctx := t.Context()
	input := submission(t, db)
	saved := pendingDraft(t, ctx, s, 1, input)
	current := reviewedSubmission(t, ctx, s, saved.SubmissionID)
	original := string(input.Documents[0])
	input.SubmissionID, input.Comment = saved.SubmissionID, "Must roll back"
	input.Documents = [][]byte{[]byte("%PDF-1.7\nreplacement\n%%EOF")}
	base := s.storage.(writableStorage)
	for _, mode := range []string{"storage", "database", "invalid"} {
		t.Run(mode, func(t *testing.T) {
			storage := &failingStorage{writableStorage: base}
			s.storage = storage
			edit := input
			switch mode {
			case "storage":
				storage.failAt = 1
			case "database":
				execFixture(t, db, `CREATE TRIGGER fail_edit BEFORE UPDATE OF comment ON archive BEGIN SELECT RAISE(FAIL,'forced edit failure'); END`)
				defer execFixture(t, db, `DROP TRIGGER fail_edit`)
			case "invalid":
				edit.Assignments = []Assignment{{ModuleID: "999", Version: "2023"}}
			}
			if _, err := s.EditSubmission(ctx, 2, edit, current.EditToken); err == nil {
				t.Fatal("invalid or failed edit reported success")
			}
			if mode == "invalid" && storage.calls != 0 {
				t.Fatal("invalid edit contacted storage")
			}
			if updated := reviewedSubmission(t, ctx, s, saved.SubmissionID); updated.EditToken != current.EditToken || updated.Comment != current.Comment {
				t.Fatal("failed edit changed metadata")
			}
			if got := downloadedExam(t, s, 2, saved.IDs[0]); got != original {
				t.Fatal("failed edit replaced original bytes")
			}
		})
	}
}
