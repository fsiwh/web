package events

import (
	"database/sql"
	"testing"

	"github.com/fachschaftinformatik/web/internal/publicid"
)

func reference(t *testing.T, db *sql.DB, namespace, id string) string {
	t.Helper()
	ref, err := publicid.Ensure(t.Context(), db, namespace, id)
	mustSucceed(t, err)
	return ref
}
