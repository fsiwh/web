package view

import (
	"github.com/fachschaftinformatik/web/internal/urls"
	"github.com/fachschaftinformatik/web/model"
)

type Member model.Member
type MemberRole = model.MemberRole
type TeamMember = model.TeamMember
type TeamSection = model.TeamSection
type TeamGroup = model.TeamGroup

func (m Member) URL() string       { return urls.AdminMember(m.PublicID) }
func (m Member) EditURL() string   { return m.URL() + "/edit" }
func (m Member) InviteURL() string { return m.URL() + "/invite" }
func (m Member) UserURL() string   { return urls.AdminUser(m.UserPublicID) }
func (m Member) Status() string {
	if m.UserID == 0 {
		return "Ohne Benutzerkonto"
	}
	if m.Confirmed {
		return "Bestätigt"
	}
	return "Eingeladen"
}
