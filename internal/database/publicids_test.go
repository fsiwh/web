package database

import (
	"database/sql"
	"errors"
	"io"
	"log"
	"path/filepath"
	"testing"

	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
)

func TestPublicIDReservationsSurviveConflictingWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "documents.db")
	if err := Migrate(path, log.New(io.Discard, "", 0)); err != nil {
		t.Fatal(err)
	}
	db, err := NewConnection(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	q := fixture.New(db)
	const value = "m7Qp2Vx9aK4"
	if err := q.AddPublicID(ctx, fixture.AddPublicIDParams{Namespace: "historical_documents", RecordID: "original.pdf", PublicID: value}); err != nil {
		t.Fatal(err)
	}
	if err := q.ReplacePublicID(ctx, fixture.ReplacePublicIDParams{Namespace: "publications", RecordID: "new-publication", PublicID: value}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.GetPublicID(ctx, fixture.GetPublicIDParams{Namespace: "publications", RecordID: "new-publication"}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("colliding document reservation: %v, want no row", err)
	}
	if got, err := publicid.Resolve(ctx, db, "historical_documents", value); err != nil || got != "original.pdf" {
		t.Fatal("existing document reservation changed", got, err)
	}
	const namespace, record, reserved = "albums", "42", "AAAAAAAAAAA"
	if err := q.AddPublicID(ctx, fixture.AddPublicIDParams{Namespace: namespace, RecordID: record, PublicID: reserved, Retired: 1}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		edit func() error
	}{
		{"delete", func() error {
			return q.DeletePublicID(ctx, fixture.DeletePublicIDParams{Namespace: namespace, RecordID: record})
		}},
		{"unretire", func() error {
			return q.SetPublicIDRetired(ctx, fixture.SetPublicIDRetiredParams{Namespace: namespace, RecordID: record, Retired: 0})
		}},
		{"rewrite", func() error {
			return q.SetPublicID(ctx, fixture.SetPublicIDParams{Namespace: namespace, RecordID: record, PublicID: value})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.edit(); err == nil {
				t.Errorf("accepted %s of a retired reservation", tc.name)
			}
		})
	}
	if err := q.ReplacePublicID(ctx, fixture.ReplacePublicIDParams{Namespace: namespace, RecordID: "43", PublicID: reserved}); err != nil {
		t.Fatal(err)
	}
	if got, err := q.GetPublicID(ctx, fixture.GetPublicIDParams{Namespace: namespace, RecordID: record}); err != nil || got.PublicID != reserved || got.Retired != 1 {
		t.Fatalf("retired reservation = %v, %v; want %s still retired", got, err, reserved)
	}
}
