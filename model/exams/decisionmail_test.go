package exams

import (
	"testing"
)

type decisionMailRecorder struct {
	submissionMailRecorder
	approved bool
}

func (m *decisionMailRecorder) SendSubmissionDecisionEmail(to, name, id string, approved bool) error {
	m.approved = approved
	return m.SendSubmissionEmail(to, name, id)
}

func TestSubmissionDecisionMailRetryAndReversal(t *testing.T) {
	for _, approved := range []bool{true, false} {
		t.Run(map[bool]string{true: "approved", false: "rejected"}[approved], func(t *testing.T) {
			s, db := reviewService(t)
			ctx := t.Context()
			draft := saveDraft(t, ctx, s, 1, submission(t, db))
			mailer := &decisionMailRecorder{}
			mustSucceed(t, s.Submit(ctx, 1, draft.SubmissionID))
			if err := s.DeliverSubmissionDecisionMail(ctx, mailer); err != nil || mailer.calls != 0 {
				t.Fatal("pending submission sent a decision", err)
			}
			for range 2 {
				mustSucceed(t, s.Review(ctx, 2, draft.SubmissionID, approved))
			}
			checkMailRetry(t, &mailer.submissionMailRecorder, func() error { return s.DeliverSubmissionDecisionMail(ctx, mailer) }, func() {
				execFixture(t, db, `UPDATE users SET email='submitter@example.org',name='Submitter' WHERE id=1`)
			}, "submitter@example.org", "Submitter", draft.SubmissionID)
			if mailer.approved != approved {
				t.Fatalf("mail approved=%v, want %v", mailer.approved, approved)
			}
			// Reversals notify the owner, coalescing undelivered intermediate decisions.
			for _, decision := range []bool{!approved, approved, !approved} {
				mustSucceed(t, s.Review(ctx, 2, draft.SubmissionID, decision))
			}
			if err := s.DeliverSubmissionDecisionMail(ctx, mailer); err != nil || mailer.calls != 3 || mailer.approved == approved {
				t.Fatal("latest reversed decision not delivered", err)
			}
		})
	}
}

func TestDecisionMailDropsInactiveOwners(t *testing.T) {
	for _, change := range []string{
		`UPDATE users SET active=0 WHERE id=1`,
		`UPDATE users SET verified=0 WHERE id=1`,
		`UPDATE users SET deleted_at='2026-10-22T00:00:00Z' WHERE id=1`,
	} {
		t.Run(change, func(t *testing.T) {
			s, db := reviewService(t)
			ctx := t.Context()
			draft := pendingDraft(t, ctx, s, 1, submission(t, db))
			mustSucceed(t, s.Review(ctx, 2, draft.SubmissionID, false))
			execFixture(t, db, change)
			mailer := &decisionMailRecorder{}
			if err := s.DeliverSubmissionDecisionMail(ctx, mailer); err != nil || mailer.calls != 0 {
				t.Fatal("ineligible owner received mail", err)
			}
			var count int
			if err := db.QueryRow(`SELECT count(*) FROM submission_decision_mail_outbox`).Scan(&count); err != nil || count != 0 {
				t.Fatal("ineligible message retained", err)
			}
		})
	}
}
