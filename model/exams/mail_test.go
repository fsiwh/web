package exams

import (
	"errors"
	"testing"
)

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
	// Even a stale subscription cannot bypass reviewer authorization.
	execFixture(t, db, `INSERT INTO submission_mail_subscriptions(user_id) VALUES(3)`)
	draft := saveDraft(t, ctx, s, 1, submission(t, db))
	mailer := &submissionMailRecorder{}
	if err := s.DeliverSubmissionMail(ctx, mailer); err != nil || mailer.calls != 0 {
		t.Fatal("draft sent a notification", err)
	}
	for range 2 {
		mustSucceed(t, s.Submit(ctx, 1, draft.SubmissionID))
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM submission_mail_outbox`).Scan(&count); err != nil || count != 1 {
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
	execFixture(t, db, `CREATE TRIGGER fail_submission_mail BEFORE INSERT ON submission_mail_outbox BEGIN SELECT RAISE(FAIL,'outbox unavailable'); END`)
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
		`UPDATE archive_requests SET status='approved'`,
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
			if err := db.QueryRow(`SELECT count(*) FROM submission_mail_outbox`).Scan(&count); err != nil || count != 0 {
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
