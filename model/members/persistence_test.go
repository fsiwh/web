package members

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"slices"
	"testing"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/testdb"
	"github.com/fachschaftinformatik/web/internal/testdb/fixture"
	"github.com/fachschaftinformatik/web/model/users"
)

func memberDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := database.NewConnection(testdb.Path(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func openStore(t *testing.T, db *sql.DB) *Store {
	t.Helper()
	s, err := Open(t.Context(), db)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func seed(t *testing.T, calls ...func(context.Context) error) {
	t.Helper()
	for _, call := range calls {
		if err := call(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func invitationStore(t *testing.T) (*Store, *users.Service, *sql.DB) {
	t.Helper()
	db := memberDB(t)
	s := openStore(t, db)
	for _, r := range []MemberRole{
		{ID: "create", Group: "board", Title: "Finance"},
		{ID: "create", Group: "departments", Title: "Sport"},
	} {
		if fields := s.SaveRole(r); len(fields) != 0 {
			t.Fatalf("SaveRole(%q): %v", r.Title, fields)
		}
	}
	identity := users.NewService(db, "https://example.invalid", users.DomainPolicy{Accounts: []string{"council.example.invalid"}})
	return s, identity, db
}

func inviteToken(t *testing.T, db *sql.DB) string {
	t.Helper()
	link, err := fixture.New(db).InvitationLink(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(link)
	if err != nil || u.Path != "/invitation/accept" || u.Query().Get("token") == "" {
		t.Fatalf("expected invitation setup link: path or token invalid (%v)", err)
	}
	return u.Query().Get("token")
}

func onlyMember(t *testing.T, s *Store) Member {
	t.Helper()
	got := s.Members()
	if len(got) != 1 {
		t.Fatalf("Members() returned %d entries, want 1", len(got))
	}
	return got[0]
}

func onlyRole(t *testing.T, s *Store, group string) MemberRole {
	t.Helper()
	got := s.Roles(group)
	if len(got) != 1 {
		t.Fatalf("Roles(%q) returned %d entries, want 1", group, len(got))
	}
	return got[0]
}

func requireEmpty(t *testing.T, db *sql.DB, tables ...string) {
	t.Helper()
	q := fixture.New(db)
	counts := map[string]func(context.Context) (int64, error){
		"users": q.CountUsers, "functions": q.CountFunctions, "user_functions": q.CountAssignments,
		"user_tokens": q.CountTokens, "mail_outbox": q.CountMail,
	}
	for _, table := range tables {
		n, err := counts[table](t.Context())
		if err != nil || n != 0 {
			t.Errorf("%s contains %d rows, %v; want empty", table, n, err)
		}
	}
}

func TestMemberAssignments(t *testing.T) {
	t.Run("open does not seed", func(t *testing.T) {
		db := memberDB(t)
		for range 2 {
			s := openStore(t, db)
			if len(s.Members()) != 0 || len(s.Roles("board")) != 0 {
				t.Error("empty store returned members or board roles")
			}
		}
		requireEmpty(t, db, "users", "functions", "user_functions")
	})

	t.Run("editor invitation survives reopen", func(t *testing.T) {
		s, identity, db := invitationStore(t)
		ctx := t.Context()
		groups := []string{"board", "departments"}
		var ids []string
		for _, group := range groups {
			ids = append(ids, onlyRole(t, s, group).PublicID)
		}
		const email = "alex@council.example.invalid"
		if fields, err := s.InviteAccount(ctx, identity, "Alex Example", "ALEX@COUNCIL.EXAMPLE.INVALID", "editor", ids); err != nil || len(fields) != 0 {
			t.Fatalf("InviteAccount: fields %v, error %v", fields, err)
		}
		p := onlyMember(t, s)
		if p.UserID == 0 || p.Confirmed || p.AccountEmail != email || p.Email != "" || p.AccessRole != "editor" {
			t.Fatalf("invited member = %+v, want pending editor with private normalized login", p)
		}
		old := inviteToken(t, db)
		if queued, err := s.Resend(ctx, identity, p.ID); err != nil || !queued {
			t.Fatalf("Resend = %v, %v; want queued", queued, err)
		}
		current := inviteToken(t, db)
		if _, err := identity.Invitation(ctx, old); !errors.Is(err, users.ErrToken) {
			t.Errorf("replaced invitation = %v, want ErrToken", err)
		}
		if err := identity.ConsumeToken(ctx, current, "verify", ""); !errors.Is(err, users.ErrToken) {
			t.Errorf("verification without password setup = %v, want ErrToken", err)
		}
		const password = "synthetic password"
		if err := identity.AcceptInvitation(ctx, current, password); err != nil {
			t.Fatalf("AcceptInvitation: %v", err)
		}
		if err := identity.AcceptInvitation(ctx, current, "another password"); !errors.Is(err, users.ErrToken) {
			t.Errorf("reused invitation = %v, want ErrToken", err)
		}
		if id, err := identity.Login(ctx, email, password); err != nil || id != p.UserID {
			t.Errorf("Login = %d, %v; want %d", id, err, p.UserID)
		}
		reopened := openStore(t, db)
		if got := onlyMember(t, reopened); got.UserID != p.UserID || got.PublicID != p.PublicID || !got.Confirmed {
			t.Errorf("reopened member = %+v, want same confirmed account", got)
		}
		for i, group := range groups {
			role := onlyRole(t, reopened, group)
			if role.PublicID != ids[i] || !slices.Equal(role.MemberIDs, []string{p.ID}) {
				t.Errorf("reopened %s role = %+v, want original role assigned to %s", group, role, p.ID)
			}
		}
	})

	t.Run("admin access and existing credentials", func(t *testing.T) {
		s, identity, db := invitationStore(t)
		ctx := t.Context()
		const email, password = "robin@council.example.invalid", "synthetic password"
		if fields, err := s.InviteAccount(ctx, identity, "Robin Example", email, "admin", nil); err != nil || len(fields) != 0 {
			t.Fatalf("InviteAccount without functions: fields %v, error %v", fields, err)
		}
		if err := identity.AcceptInvitation(ctx, inviteToken(t, db), password); err != nil {
			t.Fatal(err)
		}
		p := onlyMember(t, s)
		if session, err := identity.CreateSession(ctx, p.UserID); err != nil || !session.CanAdmin() {
			t.Fatalf("invited account lacks admin access: %v", err)
		}
		role := onlyRole(t, s, "board")
		if fields, err := s.InviteAccount(ctx, identity, "Ignored Name", email, "editor", []string{role.PublicID}); err != nil || len(fields) != 0 {
			t.Fatalf("assign confirmed account: fields %v, error %v", fields, err)
		}
		if got := onlyMember(t, s); got.UserID != p.UserID || got.Name != "Robin Example" || got.AccessRole != "admin" || !got.Confirmed {
			t.Errorf("assignment changed existing identity: %+v", got)
		}
		if id, err := identity.Login(ctx, email, password); err != nil || id != p.UserID {
			t.Errorf("existing credentials: Login = %d, %v; want %d", id, err, p.UserID)
		}
		if got := onlyRole(t, s, "board").MemberIDs; !slices.Equal(got, []string{p.ID}) {
			t.Errorf("assignments = %v, want [%s]", got, p.ID)
		}
		if fields := s.SaveMember(Member{ID: p.ID, Name: "Robin Updated"}); len(fields) != 0 {
			t.Fatal(fields)
		}
		if got := s.AssignableMembers(); len(got) != 1 || got[0].Name != "Robin Updated" || got[0].AccessRole != "admin" {
			t.Fatalf("profile edit changed access: %+v", got)
		}
		requireEmpty(t, db, "mail_outbox")
	})

	t.Run("invalid functions", func(t *testing.T) {
		s, identity, db := invitationStore(t)
		for _, ids := range [][]string{nil, {"AAAAAAAAAAA"}} {
			fields, err := s.InviteAccount(t.Context(), identity, "Alex Example", "alex@council.example.invalid", "editor", ids)
			if err != nil || fields["functions"] == "" {
				t.Fatalf("InviteAccount with %v: fields %v, error %v; want functions error", ids, fields, err)
			}
			requireEmpty(t, db, "users", "user_functions", "mail_outbox")
		}
	})

	t.Run("failed assignment rolls back invitation", func(t *testing.T) {
		s, identity, db := invitationStore(t)
		ids := []string{onlyRole(t, s, "board").PublicID, onlyRole(t, s, "departments").PublicID}
		var failed error
		save := func(q *database.Queries, ctx context.Context, p database.AssignMemberParams) error {
			if p.Position == 0 {
				return q.AssignMember(ctx, p)
			}
			p.FunctionID = "nonexistent"
			failed = q.AssignMember(ctx, p)
			return failed
		}
		if fields, err := s.inviteAccount(t.Context(), identity, "Alex Example", "alex@council.example.invalid", "editor", ids, save); failed == nil || !errors.Is(err, failed) {
			t.Fatalf("InviteAccount: fields %v, error %v; want injected assignment failure", fields, err)
		}
		requireEmpty(t, db, "users", "user_functions", "user_tokens", "mail_outbox")
		reopened := openStore(t, db)
		if len(reopened.Members()) != 0 || len(onlyRole(t, reopened, "board").MemberIDs) != 0 {
			t.Error("failed invitation published a partial change")
		}
	})

	t.Run("replacement keeps assignment order", func(t *testing.T) {
		db := memberDB(t)
		q := fixture.New(db)
		seed(t, q.SeedOrderUsers, q.SeedOrderRoles, q.SeedOrderAssignments)
		s := openStore(t, db)
		role := onlyRole(t, s, "board")
		role.MemberIDs = []string{"2", "1", "2"}
		if fields := s.SaveRole(role); len(fields) != 0 {
			t.Fatalf("SaveRole: fields %v", fields)
		}
		want := []string{"2", "1"}
		for _, store := range []*Store{s, openStore(t, db)} {
			got := onlyRole(t, store, "board")
			if got.PublicID != role.PublicID || !slices.Equal(got.MemberIDs, want) {
				t.Errorf("assignment = %v for %q, want %v for %q", got.MemberIDs, got.PublicID, want, role.PublicID)
			}
		}
	})
}
