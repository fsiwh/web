package testdb

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
)

func TestPathCreatesIsolatedSchemaCopies(t *testing.T) {
	open := func() *database.Queries {
		t.Helper()
		db, err := database.NewConnection(Path(t))
		if err != nil {
			t.Fatalf("open schema copy: %v", err)
		}
		t.Cleanup(func() { db.Close() })
		return database.New(db)
	}
	ctx := t.Context()
	const id = 72001
	first := open()
	if _, err := first.CreateProgram(ctx, database.CreateProgramParams{ID: id, Name: "First study program"}); err != nil {
		t.Fatalf("write to first migrated copy: %v", err)
	}

	second := open()
	if got, err := second.GetProgram(ctx, id); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("second copy GetProgram(%d) = %+v, %v; want sql.ErrNoRows", id, got, err)
	}
	if _, err := second.CreateProgram(ctx, database.CreateProgramParams{ID: id, Name: "Second study program"}); err != nil {
		t.Fatalf("write to second migrated copy: %v", err)
	}
	for _, copy := range []struct {
		db   *database.Queries
		name string
	}{{first, "First study program"}, {second, "Second study program"}} {
		if got, err := copy.db.GetProgram(ctx, id); err != nil || got.Name != copy.name {
			t.Errorf("GetProgram(%d) = %q, %v; want %q", id, got.Name, err, copy.name)
		}
	}
}
