package exams

import (
	"errors"
	"testing"
)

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
		{"approval", `CREATE TRIGGER fail_review BEFORE UPDATE OF status ON archive_requests WHEN NEW.status='approved' BEGIN SELECT RAISE(FAIL,'forced review failure'); END`, Pending, true},
		{"rejection", `CREATE TRIGGER fail_reject BEFORE UPDATE OF status ON archive_requests WHEN NEW.status='rejected' BEGIN SELECT RAISE(FAIL,'forced review failure'); END`, Approved, false},
		{"decision outbox", `CREATE TRIGGER fail_decision_mail BEFORE INSERT ON submission_decision_mail_outbox BEGIN SELECT RAISE(FAIL,'outbox unavailable'); END`, Pending, true},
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
	if err := db.QueryRow("SELECT count(*) FROM archive_group_aliases WHERE group_id=canonical_group_id").Scan(&cycles); err != nil || cycles != 0 {
		t.Fatal("reapproval created a cyclic alias")
	}
}
