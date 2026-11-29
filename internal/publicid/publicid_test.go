package publicid

import (
	"database/sql"
	"errors"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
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
				if got := Valid(tc.value); got != tc.valid {
					t.Errorf("Valid(%q) = %t; want %t", tc.value, got, tc.valid)
				}
			})
		}
	})

	t.Run("allocation, lookup, namespace and retirement", func(t *testing.T) {
		ctx, db := t.Context(), openDB(t)
		const namespace, key = "posts", "307"
		if id, err := Lookup(ctx, db, namespace, key); id != "" || !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("Lookup before allocation = %q, %v; want sql.ErrNoRows", id, err)
		}
		var count int
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM public_ids`).Scan(&count); err != nil || count != 0 {
			t.Fatalf("count after read = %d, %v; want an empty ID store", count, err)
		}
		id, err := Ensure(ctx, db, namespace, key)
		if err != nil || !Valid(id) {
			t.Fatalf("Ensure = %q, %v; want a canonical public ID", id, err)
		}
		if got, err := Ensure(ctx, db, namespace, "308"); err != nil || !Valid(got) || got == id {
			t.Errorf("Ensure for a separate record = %q, %v; want a canonical ID distinct from %q", got, err, id)
		}
		if got, err := Ensure(ctx, db, namespace, key); err != nil || got != id {
			t.Errorf("repeat Ensure = %q, %v; want %q", got, err, id)
		}
		if got, err := Lookup(ctx, db, namespace, key); err != nil || got != id {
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
				got, err := Resolve(t.Context(), db, tc.namespace, tc.input)
				if got != tc.record || !errors.Is(err, tc.wantErr) {
					t.Errorf("Resolve(%q, %q) = %q, %v; want %q, %v", tc.namespace, tc.input, got, err, tc.record, tc.wantErr)
				}
			})
		}
		if _, err := db.ExecContext(ctx, `UPDATE public_ids SET retired=1 WHERE namespace=? AND record_id=?`, namespace, key); err != nil {
			t.Fatalf("retire fixture record: %v", err)
		}
		if got, err := Ensure(ctx, db, namespace, key); got != "" || !errors.Is(err, ErrRetired) {
			t.Errorf("Ensure for retired record = %q, %v; want ErrRetired", got, err)
		}
		if got, err := Resolve(ctx, db, namespace, id); got != "" || !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("Resolve for retired record = %q, %v; want sql.ErrNoRows", got, err)
		}
		if got, err := Lookup(ctx, db, namespace, key); got != "" || !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("Lookup for retired record = %q, %v; want sql.ErrNoRows", got, err)
		}
	})

	t.Run("retry a reserved value without reassigning it", func(t *testing.T) {
		ctx, db := t.Context(), openDB(t)
		const taken, free = "AAAAAAAAAAE", "AAAAAAAAAAI"
		if _, err := db.ExecContext(ctx, `INSERT INTO public_ids(namespace, record_id, public_id) VALUES (?, ?, ?)`, "posts", "101", taken); err != nil {
			t.Fatalf("reserve fixture ID: %v", err)
		}
		calls := 0
		got, err := ensure(ctx, db, "posts", "102", func() string {
			calls++
			if calls == 1 {
				return taken
			}
			return free
		})
		if err != nil || got != free {
			t.Fatalf("allocation with first choice reserved = %q, %v; want %q", got, err, free)
		}
		if got, err := ensure(ctx, db, "posts", "103", func() string { return taken }); got != "" || err == nil || !strings.Contains(err.Error(), "collision") {
			t.Errorf("allocation without a free choice = %q, %v; want collision exhaustion", got, err)
		}
		if got, err := Resolve(ctx, db, "posts", taken); got != "101" || err != nil {
			t.Errorf("Resolve of reserved ID after collisions = %q, %v; want original record 101", got, err)
		}
		if got, err := Resolve(ctx, db, "posts", free); got != "102" || err != nil {
			t.Errorf("Resolve of allocated ID after retry = %q, %v; want record 102", got, err)
		}
	})
}

// The migration package separately verifies schema and trigger behavior. Keep
// this fixture local so the allocator's collision source can be deterministic.
func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(t.Context(), `CREATE TABLE public_ids (
		namespace TEXT NOT NULL,
		record_id TEXT NOT NULL,
		public_id TEXT NOT NULL,
		retired INTEGER NOT NULL DEFAULT 0,
		UNIQUE(namespace, record_id),
		UNIQUE(namespace, public_id)
	)`); err != nil {
		t.Fatalf("create ID store: %v", err)
	}
	return db
}
