package model

import (
	"context"
	"strings"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
)

func resolveSubmission(ctx context.Context, db database.DBTX, value string) (string, error) {
	id, err := publicid.Resolve(ctx, db, "submissions", value)
	if err != nil {
		return "", ErrNotFound
	}
	return id, nil
}

func DegreeValue(label string) string { return strings.ToLower(label) }

func DegreeLabel(value string) string {
	switch value {
	case "bachelor":
		return "Bachelor"
	case "master":
		return "Master"
	default:
		return value
	}
}
