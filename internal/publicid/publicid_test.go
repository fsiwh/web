package publicid_test

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/internal/publicid/registry"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
)

func TestOpaquePublicIDContract(t *testing.T) {
	t.Run("canonical URL-safe encoding", func(t *testing.T) {
		for _, tc := range []struct {
			name, value string
			valid       bool
		}{
			{"zero bytes", "AAAAAAAAAAA", true},
			{"URL-safe symbols", "-_________8", true},
			{"empty", "", false},
			{"short record key", "307", false},
			{"explicit padding", "AAAAAAAAAAA=", false},
			{"nonzero trailing bits", "AAAAAAAAAAB", false},
			{"standard base64 slash", "/AAAAAAAAAA", false},
			{"standard base64 plus", "+AAAAAAAAAA", false},
			{"line break", "AAAAA\nAAAAA", false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if got := publicid.Valid(tc.value); got != tc.valid {
					t.Errorf("publicid.Valid(%q) = %t; want %t", tc.value, got, tc.valid)
				}
			})
		}
	})

	t.Run("allocation, lookup, namespace and retirement", func(t *testing.T) {
		ctx, db := t.Context(), openDB(t)
		const namespace, key = "posts", "307"
		if id, err := publicid.Lookup(ctx, db, namespace, key); id != "" || !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("Lookup before allocation = %q, %v; want sql.ErrNoRows", id, err)
		}
		if count, err := fixture.New(db).CountReferencesByNamespace(ctx, namespace); err != nil || count != 0 {
			t.Fatalf("count after read = %d, %v; want an empty ID store", count, err)
		}
		id, err := publicid.Ensure(ctx, db, namespace, key)
		if err != nil || !publicid.Valid(id) {
			t.Fatalf("Ensure = %q, %v; want a canonical public ID", id, err)
		}
		if got, err := publicid.Ensure(ctx, db, namespace, "308"); err != nil || !publicid.Valid(got) || got == id {
			t.Errorf("Ensure for a separate record = %q, %v; want a canonical ID distinct from %q", got, err, id)
		}
		if got, err := publicid.Ensure(ctx, db, namespace, key); err != nil || got != id {
			t.Errorf("repeat Ensure = %q, %v; want %q", got, err, id)
		}
		if got, err := publicid.Lookup(ctx, db, namespace, key); err != nil || got != id {
			t.Errorf("Lookup of active record = %q, %v; want %q", got, err, id)
		}
		for _, tc := range []struct {
			name, namespace, input, record string
			wantErr                        error
		}{
			{"public ID round trip", namespace, id, key, nil},
			{"internal record key", namespace, key, "", sql.ErrNoRows},
			{"another namespace", "albums", id, "", sql.ErrNoRows},
		} {
			t.Run(tc.name, func(t *testing.T) {
				got, err := publicid.Resolve(t.Context(), db, tc.namespace, tc.input)
				if got != tc.record || !errors.Is(err, tc.wantErr) {
					t.Errorf("publicid.Resolve(%q, %q) = %q, %v; want %q, %v", tc.namespace, tc.input, got, err, tc.record, tc.wantErr)
				}
			})
		}
		if err := fixture.New(db).RetireFixtureReference(ctx, fixture.RetireFixtureReferenceParams{Namespace: namespace, RecordID: key}); err != nil {
			t.Fatalf("retire fixture record: %v", err)
		}
		if got, err := publicid.Ensure(ctx, db, namespace, key); got != "" || !errors.Is(err, publicid.ErrRetired) {
			t.Errorf("Ensure for retired record = %q, %v; want ErrRetired", got, err)
		}
		if got, err := publicid.Resolve(ctx, db, namespace, id); got != "" || !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("Resolve for retired record = %q, %v; want sql.ErrNoRows", got, err)
		}
		if got, err := publicid.Lookup(ctx, db, namespace, key); got != "" || !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("Lookup for retired record = %q, %v; want sql.ErrNoRows", got, err)
		}
	})

	t.Run("retry a reserved value without reassigning it", func(t *testing.T) {
		ctx, db := t.Context(), openDB(t)
		const taken, free = "AAAAAAAAAAE", "AAAAAAAAAAI"
		if _, err := registry.New(db).InsertReservation(ctx, registry.InsertReservationParams{Namespace: "posts", RecordID: "101", PublicID: taken}); err != nil {
			t.Fatalf("reserve fixture ID: %v", err)
		}
		calls := 0
		got, err := publicid.EnsureWithSource(ctx, db, "posts", "102", func() string {
			calls++
			if calls == 1 {
				return taken
			}
			return free
		})
		if err != nil || got != free {
			t.Fatalf("allocation with first choice reserved = %q, %v; want %q", got, err, free)
		}
		if got, err := publicid.EnsureWithSource(ctx, db, "posts", "103", func() string { return taken }); got != "" || err == nil || !strings.Contains(err.Error(), "collision") {
			t.Errorf("allocation without a free choice = %q, %v; want collision exhaustion", got, err)
		}
		if got, err := publicid.Resolve(ctx, db, "posts", taken); got != "101" || err != nil {
			t.Errorf("Resolve of reserved ID after collisions = %q, %v; want original record 101", got, err)
		}
		if got, err := publicid.Resolve(ctx, db, "posts", free); got != "102" || err != nil {
			t.Errorf("Resolve of allocated ID after retry = %q, %v; want record 102", got, err)
		}
	})
}

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := database.NewConnection(testdb.Path(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}
