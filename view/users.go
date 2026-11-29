package view

import (
	"github.com/fachschaftinformatik/web/internal/urls"
	"github.com/fachschaftinformatik/web/model"
)

type User model.User
type Program = model.Program

func (u User) URL() string        { return urls.AdminUser(u.PublicID) }
func (u User) ResetURL() string   { return u.URL() + "/reset" }
func (u User) ConfirmURL() string { return u.URL() + "/confirm" }
func (u User) Permission() string {
	switch u.Role {
	case "admin":
		return "Administration"
	case "editor":
		return "Redaktion"
	case "user":
		return "Studierende"
	}
	return u.Role
}
func (u User) Status() string {
	if u.Active {
		return "Aktiv"
	}
	return "Inaktiv"
}
