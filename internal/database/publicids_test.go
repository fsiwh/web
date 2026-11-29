package database

import (
	"context"
	"io"
	"log"
	"path/filepath"
	"testing"

	"github.com/fachschaftinformatik/web/internal/publicid"
)

func TestOrganizationalDocumentsShareOnePublicURLNamespace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "documents.db")
	if err := Migrate(path, log.New(io.Discard, "", 0)); err != nil {
		t.Fatal(err)
	}
	db, err := NewConnection(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const value = "m7Qp2Vx9aK4"
	if _, err := db.Exec(`INSERT INTO public_ids(namespace,record_id,public_id) VALUES('historical_documents','original.pdf',?)`, value); err != nil {
		t.Fatal(err)
	}
	for _, prefix := range []string{"INSERT", "INSERT OR REPLACE"} {
		result, err := db.Exec(prefix+` INTO public_ids(namespace,record_id,public_id) VALUES('publications','new-publication',?)`, value)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := result.RowsAffected(); n != 0 {
			t.Fatal("two documents acquired the same /documents/{id} address")
		}
	}
	if got, err := publicid.Resolve(context.Background(), db, "historical_documents", value); err != nil || got != "original.pdf" {
		t.Fatal("existing document reservation changed", got, err)
	}
}
