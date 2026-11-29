package exams

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
)

func (s *Service) SubmissionMailPreference(ctx context.Context, userID int64) (enabled, permitted bool, err error) {
	role, err := accountRole(ctx, s.db, userID)
	if err != nil {
		return false, false, err
	}
	if !canReview(role) {
		return false, false, nil
	}
	preference, err := database.New(s.db).ExamMailPreference(ctx, userID)
	return preference != 0, true, err
}

func (s *Service) SaveSubmissionMailPreference(ctx context.Context, userID int64, enabled bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := requireReviewer(ctx, tx, userID); err != nil {
		return err
	}
	queries := database.New(tx)
	if enabled {
		err = queries.ExamSubscribeMail(ctx, userID)
	} else {
		err = queries.ExamUnsubscribeMail(ctx, userID)
		if err == nil {
			err = queries.ExamClearUserMail(ctx, userID)
		}
	}
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	audit.Audit(ctx, "submission.mail_preference", "success", userID, slog.Bool("enabled", enabled))
	return nil
}

type SubmissionMailer interface {
	SendSubmissionEmail(to, name, submissionID string) error
}

type SubmissionDecisionMailer interface {
	SendSubmissionDecisionEmail(to, name, submissionID string, approved bool) error
}

func (s *Service) DeliverSubmissionDecisionMail(ctx context.Context, mailer SubmissionDecisionMailer) error {
	queries := database.New(s.db)
	if err := queries.ExamPruneDecisionMail(ctx); err != nil {
		return err
	}
	rows, err := queries.ExamDecisionMailBatch(ctx)
	if err != nil {
		return err
	}
	var pending []submissionMessage
	for _, row := range rows {
		pending = append(pending, submissionMessage{id: row.ID, userID: row.UserID, submissionID: row.SubmissionID, to: row.Email, name: row.Name, status: Status(row.Status)})
	}
	return s.deliverMail(ctx, "submission.decision_mail", "submission decision mail", pending, func(m submissionMessage, publicID string) error {
		return mailer.SendSubmissionDecisionEmail(m.to, m.name, publicID, m.status == Approved)
	}, func(m submissionMessage) error {
		return queries.ExamAckDecisionMail(ctx, m.id)
	})
}

func (s *Service) DeliverSubmissionMail(ctx context.Context, mailer SubmissionMailer) error {
	queries := database.New(s.db)
	if err := queries.ExamPruneReviewerMail(ctx); err != nil {
		return err
	}
	rows, err := queries.ExamReviewerMailBatch(ctx)
	if err != nil {
		return err
	}
	var pending []submissionMessage
	for _, row := range rows {
		pending = append(pending, submissionMessage{userID: row.UserID, submissionID: row.SubmissionID, to: row.Email, name: row.Name})
	}
	return s.deliverMail(ctx, "submission.mail", "submission mail", pending, func(m submissionMessage, publicID string) error {
		return mailer.SendSubmissionEmail(m.to, m.name, publicID)
	}, func(m submissionMessage) error {
		return queries.ExamAckReviewerMail(ctx, database.ExamAckReviewerMailParams{SubmissionID: m.submissionID, UserID: m.userID})
	})
}

type submissionMessage struct {
	id, userID             int64
	submissionID, to, name string
	status                 Status
}

func (s *Service) deliverMail(ctx context.Context, event, label string, pending []submissionMessage, send func(submissionMessage, string) error, acknowledge func(submissionMessage) error) error {
	var failures []error
	for _, m := range pending {
		if err := ctx.Err(); err != nil {
			return err
		}
		id, err := publicid.Lookup(ctx, s.db, "submissions", m.submissionID)
		if err != nil {
			return err
		}
		if err := send(m, id); err != nil {
			audit.Audit(ctx, event, "smtp_failed", m.userID, slog.String("submission_id", id))
			failures = append(failures, fmt.Errorf("deliver %s: %w", label, err))
			continue
		}
		if err := acknowledge(m); err != nil {
			return err
		}
		audit.Audit(ctx, event, "smtp_accepted", m.userID, slog.String("submission_id", id))
	}
	return errors.Join(failures...)
}
