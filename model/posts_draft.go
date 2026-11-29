package model

import (
	"github.com/fachschaftinformatik/web/internal/content"
	"context"
	"database/sql"
	"errors"

	"github.com/fachschaftinformatik/web/internal/database"
)

type PostDraft struct {
	Title, Body, Type, Tags, Date, Time, Location string
}


func (d PostDraft) Validate() []FieldError {
	errors := content.ValidateText(d.Title, d.Body)
	switch d.Type {
	case "discussion", "news", "event":
	default:
		errors = append(errors, FieldError{Field: "type", Message: "Wähle eine Beitragsart aus."})
	}
	if d.Type == "event" {
		errors = append(errors, content.ValidateSchedule(d.Date, d.Time)...)
	}
	return errors
}

func editorialPermission(ctx context.Context, q *database.Queries, user int64) error {
	_, err := q.GetEditorialRole(ctx, user)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	return err
}

func (s *Posts) CanPublish(ctx context.Context, user int64) error {
	return editorialPermission(ctx, s.q, user)
}
