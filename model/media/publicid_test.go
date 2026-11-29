package media

import (
	"database/sql"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"testing"

	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
)

func seedReferences(t *testing.T, db *sql.DB) {
	t.Helper()
	rows, err := fixture.New(db).ListMediaFixtureIdentities(t.Context())
	mustSucceed(t, err)
	for _, row := range rows {
		if _, err := publicid.Ensure(t.Context(), db, row.Namespace, row.RecordID); err != nil {
			t.Fatal(err)
		}
	}
}

func reference(t *testing.T, db *sql.DB, namespace, id string) string {
	t.Helper()
	ref, err := publicid.Lookup(t.Context(), db, namespace, id)
	mustSucceed(t, err)
	return ref
}
