package users

import (
	"context"
	"database/sql"
	"time"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/datetime"
)

const SessionIdleTimeout = 30 * time.Minute

func (s Session) Deadline() time.Time {
	if !s.IdleExpires.IsZero() && s.IdleExpires.Before(s.Expires) {
		return s.IdleExpires
	}
	return s.Expires
}

func (s *Service) TouchSession(ctx context.Context, session *Session) error {
	if !session.Authenticated || session.IdleExpires.IsZero() {
		return nil
	}
	now := time.Now().UTC()
	idle := minTime(now.Add(SessionIdleTimeout), session.Expires)
	idleAt := datetime.FormatUTC(idle)
	n, err := s.queries.TouchWebSession(ctx, database.TouchWebSessionParams{IdleExpiresAt: &idleAt, ID: digest(session.ID), Now: datetime.FormatUTC(now)})
	if err != nil {
		return err
	}
	if n != 1 {
		return sql.ErrNoRows
	}
	session.IdleExpires = idle
	return nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
