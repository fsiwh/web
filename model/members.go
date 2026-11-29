package model

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
)

type TeamMember struct {
	Name, Initials, Role, Email string
}

type TeamSection struct {
	Title, Group string
	Members      []TeamMember
}

type TeamGroup struct {
	ID, Title string
	Sections  []TeamSection
}

func (s TeamSection) SharedEmail() string {
	if len(s.Members) < 2 || s.Members[0].Email == "" {
		return ""
	}
	email := s.Members[0].Email
	for _, member := range s.Members[1:] {
		if member.Email != email {
			return ""
		}
	}
	return email
}

type Member struct {
	ID, Name, Email string
	PublicID        string
	UserID          int64
	UserPublicID    string
	AccountEmail    string
	Confirmed       bool
	AccessRole      string
}

type MemberRole struct {
	ID, Group, Title, Email string
	PublicID                string
	MemberIDs               []string
	OrganizationID          int64
	Organization            string
}

type Members struct {
	db      *sql.DB
	mu      sync.RWMutex
	members []Member
	roles   []MemberRole
}

func (s *Members) Members() []Member {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return slices.Clone(s.members)
}

func (s *Members) AssignableMembers() []Member {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []Member
	for _, u := range s.members {
		assigned := u.AccessRole == "editor" || u.AccessRole == "admin"
		for _, f := range s.roles {
			if slices.Contains(f.MemberIDs, u.ID) {
				assigned = true
				break
			}
		}
		if assigned {
			result = append(result, u)
		}
	}
	return result
}

func (s *Members) Roles(group string) []MemberRole {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []MemberRole
	for _, r := range s.roles {
		if r.Group == group {
			r.MemberIDs = slices.Clone(r.MemberIDs)
			result = append(result, r)
		}
	}
	return result
}

func validEmail(value string) bool {
	if value == "" {
		return true
	}
	a, err := mail.ParseAddress(value)
	return err == nil && a.Address == value
}

func (s *Members) SaveMember(p Member) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	errors := map[string]string{}
	p.Name, p.Email = strings.TrimSpace(p.Name), strings.TrimSpace(p.Email)
	if message := NameError(p.Name); message != "" {
		errors["name"] = message
	}
	if !validEmail(p.Email) {
		errors["email"] = "Gib eine gültige E-Mail-Adresse ein."
	}
	if len(errors) != 0 {
		return errors
	}
	if p.ID == "create" {
		return map[string]string{"name": "Lade ein Benutzerkonto ein."}
	}
	for i := range s.members {
		if s.members[i].ID == p.ID {
			old := s.members[i]
			old.Name, old.Email = p.Name, p.Email
			if old.UserID != 0 {
				if err := s.saveLinked(context.Background(), old); err != nil {
					log.Printf("Save member: %v", err)
					return map[string]string{"name": "Das Mitglied konnte nicht gespeichert werden."}
				}
				s.members[i] = old
				return nil
			}
			return map[string]string{"name": "Das Benutzerkonto wurde nicht gefunden."}
		}
	}
	return map[string]string{"name": "Dieses Mitglied wurde nicht gefunden."}
}

func (s *Members) SaveRole(r MemberRole) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	errors := map[string]string{}
	r.Title, r.Email = strings.TrimSpace(r.Title), strings.TrimSpace(r.Email)
	if r.Title == "" {
		errors["title"] = "Gib eine Bezeichnung ein."
	}
	if !validEmail(r.Email) {
		errors["email"] = "Gib eine gültige E-Mail-Adresse ein."
	}
	if r.Group != "board" && r.Group != "departments" && r.Group != "project" {
		errors["group"] = "Wähle Vorstand, Referat oder Projektstelle aus."
	}
	if r.OrganizationID == 0 {
		r.OrganizationID = 1
	}
	ctx := context.Background()
	if exists, err := database.New(s.db).MemberOrganizationExists(ctx, r.OrganizationID); err != nil || !exists {
		errors["organization"] = "Wähle eine vorhandene Organisation aus."
	}
	for _, id := range r.MemberIDs {
		if !slices.ContainsFunc(s.members, func(p Member) bool { return p.ID == id }) {
			errors["members"] = "Wähle vorhandene Mitglieder aus."
		}
	}
	if len(errors) != 0 {
		return errors
	}
	var members []string
	for _, member := range r.MemberIDs {
		if !slices.Contains(members, member) {
			members = append(members, member)
		}
	}
	r.MemberIDs = members
	index := slices.IndexFunc(s.roles, func(role MemberRole) bool { return role.ID == r.ID })
	if r.ID == "create" {
		r.ID = publicid.New()
	} else if index < 0 {
		return map[string]string{"title": "Dieser Eintrag wurde nicht gefunden."}
	}
	ref, err := s.persistRole(ctx, r)
	if err != nil {
		log.Printf("Save role: %v", err)
		return map[string]string{"title": "Die Funktion konnte nicht gespeichert werden."}
	}
	r.PublicID = ref
	if index < 0 {
		s.roles = append(s.roles, r)
	} else {
		s.roles[index] = r
	}
	return nil
}

func (s *Members) Groups() []TeamGroup {
	s.mu.RLock()
	defer s.mu.RUnlock()
	groups := []TeamGroup{{ID: "board", Title: "Vorstand"}, {ID: "departments", Title: "Referate"}, {ID: "project", Title: "Projektstellen"}}
	for i := range groups {
		for _, r := range s.roles {
			if r.Group != groups[i].ID || r.OrganizationID != 1 {
				continue
			}
			section := TeamSection{Title: r.Title}
			if r.Group == "board" {
				section.Title = "Vorstand"
			}
			for _, id := range r.MemberIDs {
				for _, p := range s.members {
					if p.ID != id {
						continue
					}
					email, role := p.Email, r.Title
					if r.Email != "" {
						email = r.Email
					}
					section.Members = append(section.Members, TeamMember{Name: p.Name, Role: role, Email: email})
				}
			}
			groups[i].Sections = append(groups[i].Sections, section)
		}
	}
	return groups
}

func (s *Members) persistRole(ctx context.Context, r MemberRole) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	q := database.New(tx)
	if err := q.UpsertMemberRole(ctx, database.UpsertMemberRoleParams{
		ID: r.ID, GroupName: r.Group, Title: r.Title, Email: r.Email, OrganizationID: r.OrganizationID,
	}); err != nil {
		return "", err
	}
	ref, err := publicid.Ensure(ctx, tx, "roles", r.ID)
	if err != nil {
		return "", err
	}
	current, err := q.ListFunctionMemberIDs(ctx, r.ID)
	if err != nil {
		return "", err
	}
	if !slices.Equal(current, r.MemberIDs) {
		if err := q.ClearFunctionMembers(ctx, r.ID); err != nil {
			return "", err
		}
		for position, id := range r.MemberIDs {
			user, err := strconv.ParseInt(id, 10, 64)
			if err != nil {
				return "", err
			}
			if err := q.AssignMember(ctx, database.AssignMemberParams{UserID: user, FunctionID: r.ID, Position: int64(position)}); err != nil {
				return "", err
			}
		}
	}
	return ref, tx.Commit()
}

func OpenMembers(ctx context.Context, db *sql.DB) (*Members, error) {
	s := &Members{db: db}
	if err := s.Refresh(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Members) Refresh(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refresh(ctx)
}

func (s *Members) refresh(ctx context.Context) error {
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

func (s *Members) Resend(ctx context.Context, identity *Users, userID string) (bool, error) {
	id, err := strconv.ParseInt(userID, 10, 64)
	if err != nil {
		return false, err
	}
	return identity.ResendConfirmation(ctx, id)
}

func (s *Members) ResolvePublicID(ctx context.Context, value string) (string, error) {
	return publicid.Resolve(ctx, s.db, "users", value)
}

func (s *Members) InviteAccount(ctx context.Context, identity *Users, name, email, role string, functions []string) (map[string]string, error) {
	return s.inviteAccount(ctx, identity, name, email, role, functions, (*database.Queries).AssignMember)
}

func (s *Members) inviteAccount(ctx context.Context, identity *Users, name, email, role string, functions []string, assign func(*database.Queries, context.Context, database.AssignMemberParams) error) (map[string]string, error) {
	fields := map[string]string{}
	name = strings.TrimSpace(name)
	if message := NameError(name); message != "" {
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
	if errors.Is(err, ErrEmailExists) {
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

func (s *Members) saveLinked(ctx context.Context, p Member) error {
	count, err := database.New(s.db).SaveMemberRecord(ctx, database.SaveMemberRecordParams{ID: p.UserID, Name: p.Name, Email: p.Email})
	if err == nil && count != 1 {
		return sql.ErrNoRows
	}
	return err
}

type Organization = database.Organizations

func (s *Members) Organizations(ctx context.Context) ([]Organization, error) {
	return database.New(s.db).ListMemberOrganizations(ctx)
}

func (s *Members) SavePublicName(ctx context.Context, actor int64, id, name string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := database.New(s.db)
	if _, err := q.GetEditorialRole(ctx, actor); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrForbidden
	} else if err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if message := NameError(name); message != "" {
		return map[string]string{"name": message}, nil
	}
	count, err := q.SetMemberPublicName(ctx, database.SetMemberPublicNameParams{ID: id, Name: name})
	if err != nil {
		return nil, err
	}
	if count != 1 {
		return nil, sql.ErrNoRows
	}
	return nil, s.refresh(ctx)
}
