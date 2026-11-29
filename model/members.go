package model

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/fachschaftinformatik/web/internal/database"
	"github.com/fachschaftinformatik/web/internal/publicid"
)

type TeamMember struct{ Name, Initials, Role, Email string }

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
	if slices.ContainsFunc(s.Members[1:], func(m TeamMember) bool { return m.Email != email }) {
		return ""
	}
	return email
}

type Member struct {
	ID, Name, Email, PublicID, UserPublicID, AccountEmail, AccessRole string
	UserID                                                            int64
	Confirmed                                                         bool
}

type MemberRole struct {
	ID, Group, Title, Email, PublicID, Organization string
	MemberIDs                                       []string
	OrganizationID                                  int64
}

type Organization = database.Org

type Members struct {
	db      *sql.DB
	mu      sync.RWMutex
	members []Member
	roles   []MemberRole
}

func OpenMembers(ctx context.Context, db *sql.DB) (*Members, error) {
	s := &Members{db: db}
	return s, s.Refresh(ctx)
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
		if isEditorial(u.AccessRole) || slices.ContainsFunc(s.roles, func(f MemberRole) bool { return slices.Contains(f.MemberIDs, u.ID) }) {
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

func (s *Members) SaveMember(p Member) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	errs := map[string]string{}
	p.Name, p.Email = strings.TrimSpace(p.Name), strings.TrimSpace(p.Email)
	if msg := NameError(p.Name); msg != "" {
		errs["name"] = msg
	}
	if !validEmail(p.Email, true) {
		errs["email"] = "Gib eine gültige E-Mail-Adresse ein."
	}
	if len(errs) != 0 {
		return errs
	}
	if p.ID == "create" {
		return map[string]string{"name": "Lade ein Benutzerkonto ein."}
	}
	i := slices.IndexFunc(s.members, func(m Member) bool { return m.ID == p.ID })
	if i < 0 {
		return map[string]string{"name": "Dieses Mitglied wurde nicht gefunden."}
	}
	old := s.members[i]
	if old.UserID == 0 {
		return map[string]string{"name": "Das Benutzerkonto wurde nicht gefunden."}
	}
	old.Name, old.Email = p.Name, p.Email
	if err := requireOneRow(database.New(s.db).SaveMemberRecord(context.Background(), database.SaveMemberRecordParams{
		ID: old.UserID, Name: old.Name, Email: old.Email,
	})); err != nil {
		log.Printf("Save member: %v", err)
		return map[string]string{"name": "Das Mitglied konnte nicht gespeichert werden."}
	}
	s.members[i] = old
	return nil
}

func (s *Members) SaveRole(r MemberRole) map[string]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	errs := map[string]string{}
	r.Title, r.Email = strings.TrimSpace(r.Title), strings.TrimSpace(r.Email)
	if r.Title == "" {
		errs["title"] = "Gib eine Bezeichnung ein."
	}
	if !validEmail(r.Email, true) {
		errs["email"] = "Gib eine gültige E-Mail-Adresse ein."
	}
	if r.Group != "board" && r.Group != "departments" && r.Group != "project" {
		errs["group"] = "Wähle Vorstand, Referat oder Projektstelle aus."
	}
	if r.OrganizationID == 0 {
		r.OrganizationID = 1
	}
	ctx := context.Background()
	if exists, err := database.New(s.db).OrgExists(ctx, r.OrganizationID); err != nil || !exists {
		errs["organization"] = "Wähle eine vorhandene Organisation aus."
	}
	var unique []string
	for _, id := range r.MemberIDs {
		if !slices.ContainsFunc(s.members, func(p Member) bool { return p.ID == id }) {
			errs["members"] = "Wähle vorhandene Mitglieder aus."
		} else if !slices.Contains(unique, id) {
			unique = append(unique, id)
		}
	}
	if len(errs) != 0 {
		return errs
	}
	r.MemberIDs = unique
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
	byID := make(map[string]Member, len(s.members))
	for _, m := range s.members {
		byID[m.ID] = m
	}
	groups := []TeamGroup{{ID: "board", Title: "Vorstand"}, {ID: "departments", Title: "Referate"}, {ID: "project", Title: "Projektstellen"}}
	for i := range groups {
		for _, r := range s.roles {
			if r.Group != groups[i].ID || r.OrganizationID != 1 {
				continue
			}
			sec := TeamSection{Title: r.Title}
			if r.Group == "board" {
				sec.Title = "Vorstand"
			}
			for _, id := range r.MemberIDs {
				if p, ok := byID[id]; ok {
					email := p.Email
					if r.Email != "" {
						email = r.Email
					}
					sec.Members = append(sec.Members, TeamMember{Name: p.Name, Role: r.Title, Email: email})
				}
			}
			groups[i].Sections = append(groups[i].Sections, sec)
		}
	}
	return groups
}

func (s *Members) persistRole(ctx context.Context, r MemberRole) (string, error) {
	return withTxVal(ctx, s.db, func(tx *sql.Tx, q *database.Queries) (string, error) {
		if err := q.UpsertRole(ctx, database.UpsertRoleParams{
			ID: r.ID, GroupName: r.Group, Title: r.Title, Email: r.Email, OrganizationID: r.OrganizationID,
		}); err != nil {
			return "", err
		}
		ref, err := publicid.Ensure(ctx, tx, "roles", r.ID)
		if err != nil {
			return "", err
		}
		current, err := q.ListRoleMemberIDs(ctx, r.ID)
		if err != nil {
			return "", err
		}
		if !slices.Equal(current, r.MemberIDs) {
			if err := q.ClearRoleMembers(ctx, r.ID); err != nil {
				return "", err
			}
			for pos, id := range r.MemberIDs {
				user, err := strconv.ParseInt(id, 10, 64)
				if err != nil {
					return "", err
				}
				if err := q.AssignMember(ctx, database.AssignMemberParams{UserID: user, FunctionID: r.ID, Position: int64(pos)}); err != nil {
					return "", err
				}
			}
		}
		return ref, nil
	})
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
	records := make([]Member, 0, len(rows))
	for _, row := range rows {
		ref, err := ensureIntID(ctx, s.db, "users", row.ID)
		if err != nil {
			return err
		}
		records = append(records, Member{
			ID: strconv.FormatInt(row.ID, 10), PublicID: ref, UserID: row.ID, UserPublicID: ref,
			Name: row.DisplayName, Email: row.PublicEmail, AccountEmail: row.Email, Confirmed: row.Verified == 1, AccessRole: row.Role,
		})
	}
	roleRows, err := q.ListMemberRoles(ctx)
	if err != nil {
		return err
	}
	roles := make([]MemberRole, 0, len(roleRows))
	positions := make(map[string]int, len(roleRows))
	for _, row := range roleRows {
		ref, err := publicid.Ensure(ctx, s.db, "roles", row.ID)
		if err != nil {
			return err
		}
		positions[row.ID] = len(roles)
		roles = append(roles, MemberRole{
			ID: row.ID, PublicID: ref, Group: row.GroupName, Title: row.Title,
			Email: row.Email, OrganizationID: row.OrganizationID, Organization: row.Organization,
		})
	}
	assignments, err := q.ListRoleMembers(ctx)
	if err != nil {
		return err
	}
	for _, a := range assignments {
		if i, ok := positions[a.FunctionID]; ok {
			roles[i].MemberIDs = append(roles[i].MemberIDs, strconv.FormatInt(a.UserID, 10))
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

func (s *Members) Organizations(ctx context.Context) ([]Organization, error) {
	return database.New(s.db).ListOrgs(ctx)
}

func (s *Members) InviteAccount(ctx context.Context, identity *Users, name, email, role string, functions []string) (map[string]string, error) {
	fields := map[string]string{}
	name = strings.TrimSpace(name)
	if msg := NameError(name); msg != "" {
		fields["name"] = msg
	}
	if msg := identity.EmailError(strings.TrimSpace(email)); msg != "" {
		fields["email"] = msg
	}
	if !isEditorial(role) {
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
	errFields, err := withTxVal(ctx, s.db, func(tx *sql.Tx, q *database.Queries) (map[string]string, error) {
		ids := make([]string, 0, len(functions))
		for _, v := range functions {
			id, err := publicid.Resolve(ctx, tx, "roles", v)
			if errors.Is(err, sql.ErrNoRows) {
				return map[string]string{"functions": "Wähle vorhandene Funktionen aus."}, nil
			}
			if err != nil {
				return nil, err
			}
			exists, err := q.RoleExists(ctx, id)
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
		for pos, id := range ids {
			if err := q.AssignMember(ctx, database.AssignMemberParams{UserID: user.ID, FunctionID: id, Position: int64(pos)}); err != nil {
				return nil, err
			}
		}
		return nil, nil
	})
	if err != nil || len(errFields) > 0 {
		return errFields, err
	}
	return nil, s.refresh(ctx)
}

func (s *Members) SavePublicName(ctx context.Context, actor int64, id, name string) (map[string]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q := database.New(s.db)
	if err := requireEditorialRole(ctx, q, actor); err != nil {
		return nil, err
	}
	name = strings.TrimSpace(name)
	if msg := NameError(name); msg != "" {
		return map[string]string{"name": msg}, nil
	}
	if err := requireOneRow(q.SetMemberPublicName(ctx, database.SetMemberPublicNameParams{ID: id, Name: name})); err != nil {
		return nil, err
	}
	return nil, s.refresh(ctx)
}
