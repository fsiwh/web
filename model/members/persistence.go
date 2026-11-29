package members

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
	"github.com/fachschaftinformatik/web/model/users"
)

func Open(ctx context.Context, db *sql.DB) (*Store, error) {
	s := &Store{db: db}
	if err := s.Refresh(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Refresh(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refresh(ctx)
}

func (s *Store) refresh(ctx context.Context) error {
	q := database.New(s.db)
	rows, err := q.ListMembers(ctx)
	if err != nil {
		return err
	}
	var records []Member
	for _, row := range rows {
		id := strconv.FormatInt(row.ID, 10)
		ref, err := publicid.Ensure(ctx, s.db, "users", id)
		if err != nil {
			return err
		}
		records = append(records, Member{ID: id, PublicID: ref, UserID: row.ID, UserPublicID: ref,
			Name: row.DisplayName, Email: row.PublicEmail, AccountEmail: row.Email, Confirmed: row.Verified == 1, AccessRole: row.Role})
	}
	roleRows, err := q.ListMemberRoles(ctx)
	if err != nil {
		return err
	}
	var roles []MemberRole
	positions := make(map[string]int, len(roleRows))
	for _, row := range roleRows {
		ref, err := publicid.Ensure(ctx, s.db, "roles", row.ID)
		if err != nil {
			return err
		}
		positions[row.ID] = len(roles)
		roles = append(roles, MemberRole{ID: row.ID, PublicID: ref, Group: row.GroupName, Title: row.Title,
			Email: row.Email, OrganizationID: row.OrganizationID, Organization: row.Organization})
	}
	assignments, err := q.ListFunctionAssignments(ctx)
	if err != nil {
		return err
	}
	for _, assignment := range assignments {
		if i, ok := positions[assignment.FunctionID]; ok {
			roles[i].MemberIDs = append(roles[i].MemberIDs, strconv.FormatInt(assignment.UserID, 10))
		}
	}
	s.members, s.roles = records, roles
	return nil
}

func (s *Store) Resend(ctx context.Context, identity *users.Service, userID string) (bool, error) {
	id, err := strconv.ParseInt(userID, 10, 64)
	if err != nil {
		return false, err
	}
	return identity.ResendConfirmation(ctx, id)
}

func (s *Store) ResolvePublicID(ctx context.Context, value string) (string, error) {
	return publicid.Resolve(ctx, s.db, "users", value)
}

func (s *Store) InviteAccount(ctx context.Context, identity *users.Service, name, email, role string, functions []string) (map[string]string, error) {
	return s.inviteAccount(ctx, identity, name, email, role, functions, (*database.Queries).AssignMember)
}

func (s *Store) inviteAccount(ctx context.Context, identity *users.Service, name, email, role string, functions []string, assign func(*database.Queries, context.Context, database.AssignMemberParams) error) (map[string]string, error) {
	fields := map[string]string{}
	name = strings.TrimSpace(name)
	if message := users.NameError(name); message != "" {
		fields["name"] = message
	}
	if message := identity.EmailError(strings.TrimSpace(email)); message != "" {
		fields["email"] = message
	}
	if role != "editor" && role != "admin" {
		fields["role"] = "Wähle eine Zugangsart aus."
	}
	if role == "editor" && len(functions) == 0 {
		fields["functions"] = "Wähle mindestens eine Funktion aus."
	}
	if len(fields) > 0 {
		return fields, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	q := database.New(tx)
	var ids []string
	for _, value := range functions {
		id, err := publicid.Resolve(ctx, tx, "roles", value)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return map[string]string{"functions": "Wähle vorhandene Funktionen aus."}, nil
			}
			return nil, err
		}
		exists, err := q.FunctionExists(ctx, id)
		if err != nil {
			return nil, err
		}
		if !exists {
			return map[string]string{"functions": "Wähle vorhandene Funktionen aus."}, nil
		}
		ids = append(ids, id)
	}
	user, err := identity.InviteAccess(ctx, tx, name, email, role)
	if errors.Is(err, users.ErrEmailExists) {
		return map[string]string{"email": err.Error()}, nil
	}
	if err != nil {
		return nil, err
	}
	for position, id := range ids {
		if err := assign(q, ctx, database.AssignMemberParams{UserID: user.ID, FunctionID: id, Position: int64(position)}); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return nil, s.refresh(ctx)
}

func (s *Store) saveLinked(ctx context.Context, p Member) error {
	count, err := database.New(s.db).SaveMemberRecord(ctx, database.SaveMemberRecordParams{ID: p.UserID, Name: p.Name, Email: p.Email})
	if err == nil && count != 1 {
		return sql.ErrNoRows
	}
	return err
}

type Organization = database.Organizations

func (s *Store) Organizations(ctx context.Context) ([]Organization, error) {
	return database.New(s.db).ListMemberOrganizations(ctx)
}
