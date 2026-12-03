package controller

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/fachschaftinformatik/web/internal/audit"
	"github.com/fachschaftinformatik/web/internal/urls"
	"github.com/fachschaftinformatik/web/model"
	"github.com/fachschaftinformatik/web/view"
)

func (c *Handler) ResendUserConfirmation(w http.ResponseWriter, r *http.Request) {

	userID, err := c.identity.ResolvePublicID(r.Context(), r.PathValue("id"))
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		c.serverError(w, err)
		return
	}
	queued, err := c.identity.ResendConfirmation(r.Context(), userID)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		c.serverError(w, err)
		return
	}
	target := urls.AdminUser(r.PathValue("id"))
	if queued {
		flash(w, "Die E-Mail zur Bestätigung wurde zum Versand vorgemerkt.")
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

func (c *Handler) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	data := view.Page{Title: "Passwort vergessen", Active: "forgot"}
	if r.Method != http.MethodPost && takeFlash(w) == "password-reset-requested" {
		data.Forgot.Submitted = true
		data.Title = "Prüfe dein E-Mail-Postfach"
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		data.Forgot.Email = strings.TrimSpace(r.PostForm.Get("email"))
		data.Forgot.EmailError = c.identity.EmailError(data.Forgot.Email)
		if data.Forgot.EmailError != "" {
			audit.Audit(r.Context(), audit.EventAccountPasswordReset, audit.OutcomeFailure, 0, audit.Reason("invalid_email"))
			status = http.StatusUnprocessableEntity
		} else {
			if err := c.identity.RequestReset(r.Context(), data.Forgot.Email); err != nil {
				c.serverError(w, err)
				return
			}
			flash(w, "password-reset-requested")
			http.Redirect(w, r, urls.ForgotPasswordPath, http.StatusSeeOther)
			return
		}

	}
	c.renderStatus(w, "forgot", false, data, status)
}

func (c *Handler) Invitation(w http.ResponseWriter, r *http.Request) {

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	page := view.Page{Title: "Einladung annehmen", Active: "register", Invite: view.InvitationPage{Value: r.URL.Query().Get("token")}}
	form := &page.Invite
	if r.Method != http.MethodPost && takeFlash(w) == "invitation-accepted" {
		form.Done = true
		c.render(w, "invite", false, page)
		return
	}
	if r.Method == http.MethodPost {
		form.Value = r.PostForm.Get("token")
	}
	invitation, err := c.identity.Invitation(r.Context(), form.Value)
	status := http.StatusOK
	switch {
	case errors.Is(err, model.ErrToken):
		form.Error = err.Error()
		status = http.StatusUnprocessableEntity
	case err != nil:
		c.serverError(w, err)
		return
	default:
		form.Name, form.Email = invitation.Name, invitation.Email
		if r.Method == http.MethodPost {
			status = http.StatusUnprocessableEntity
			password := r.PostForm.Get("password")
			if form.PasswordError = model.PasswordError(password); form.PasswordError == "" {
				err := c.identity.AcceptInvitation(r.Context(), form.Value, password)
				switch {
				case errors.Is(err, model.ErrToken):
					form.Error = err.Error()
				case err != nil:
					c.serverError(w, err)
					return
				default:
					flash(w, "invitation-accepted")
					http.Redirect(w, r, urls.AcceptInvitationPath, http.StatusSeeOther)
					return
				}
			}
		}
	}
	c.renderStatus(w, "invite", false, page, status)
}

func (c *Handler) Login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	data := view.Page{Title: "Anmelden", Active: "login"}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		data.Login.Email = strings.TrimSpace(r.PostForm.Get("email"))
		data.Login.Remember = r.PostForm.Get("remember") == "yes"

		data.Login.EmailError = c.identity.EmailError(data.Login.Email)
		if r.PostForm.Get("password") == "" {
			data.Login.PasswordError = "Gib dein Passwort ein."
		}
		if data.Login.EmailError != "" || data.Login.PasswordError != "" {
			audit.Audit(r.Context(), audit.EventAccountLogin, audit.OutcomeFailure, 0, audit.Reason("invalid_form"))
			status = http.StatusUnprocessableEntity
		} else {
			userID, err := c.identity.Login(r.Context(), data.Login.Email, r.PostForm.Get("password"))
			if err != nil {
				if !errors.Is(err, model.ErrCredentials) && !errors.Is(err, model.ErrInactive) && !errors.Is(err, model.ErrUnverified) {
					c.serverError(w, err)
					return
				}
				data.Login.PasswordError = err.Error()
				status = http.StatusUnprocessableEntity
			} else {
				response := w.(*sessionResponse)
				if err := c.identity.DeleteSession(r.Context(), response.session.ID); err != nil {
					c.serverError(w, err)
					return
				}
				s, err := c.identity.CreateLoginSession(r.Context(), userID, data.Login.Remember)
				if err != nil {
					c.serverError(w, err)
					return
				}
				c.setSessionCookie(w, r, s)
				response.session = s
				target := urls.HomePath
				if s.CanReview() {
					target = urls.AdminPath
				}
				http.Redirect(w, r, target, http.StatusSeeOther)
				return
			}
		}

	}
	c.renderStatus(w, "login", false, data, status)
}

func (c *Handler) Register(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	data := view.Page{Title: "Konto erstellen", Active: "register"}
	if r.Method != http.MethodPost && takeFlash(w) == "registration-submitted" {
		data.Register.Submitted = true
	}

	var err error
	programs, err := c.identity.Programs(r.Context())
	data.Register.Programs = programs
	if err != nil {
		c.serverError(w, err)
		return
	}
	data.Register.Versions, err = c.identity.ProgramVersions(r.Context())
	if err != nil {
		c.serverError(w, err)
		return
	}

	status := http.StatusOK
	if r.Method == http.MethodPost {
		form := &data.Register
		form.Name = strings.TrimSpace(r.PostForm.Get("name"))
		form.Email = strings.TrimSpace(r.PostForm.Get("email"))
		form.ProgramID = r.PostForm.Get("program_id")
		form.Degree = r.PostForm.Get("degree")
		form.Version = r.PostForm.Get("version")
		if form.ProgramID != "" && !slices.ContainsFunc(form.Programs, func(p view.Program) bool { return p.ID == form.ProgramID }) {
			form.ProgramError = "Bitte wähle deinen Studiengang aus."
		}
		if form.ProgramID == "" && (form.Degree != "" || form.Version != "") {
			form.ProgramError = "Bitte wähle deinen Studiengang aus."
		}
		if form.ProgramID != "" || form.Degree != "" || form.Version != "" {
			if form.Degree != "bachelor" && form.Degree != "master" {
				form.DegreeError = "Bitte wähle deinen Abschluss aus."
			} else if form.ProgramError == "" {
				if _, err := c.identity.RegistrationQualification(r.Context(), form.ProgramID, form.Degree); errors.Is(err, model.ErrQualification) {
					form.DegreeError = "Dieser Abschluss wird für den gewählten Studiengang nicht angeboten."
				} else if err != nil {
					c.serverError(w, err)
					return
				}
			}
		}
		if form.Version != "" && form.ProgramError == "" && form.DegreeError == "" {
			if err := c.identity.RegistrationVersion(r.Context(), form.ProgramID, form.Degree, form.Version); errors.Is(err, model.ErrProgramVersion) {
				form.VersionError = err.Error()
			} else if err != nil {
				c.serverError(w, err)
				return
			}
		}
		form.NameError, form.EmailError, form.PasswordError = c.identity.RegistrationErrors(form.Name, form.Email, r.PostForm.Get("password"))
		if form.NameError != "" || form.EmailError != "" || form.PasswordError != "" || form.ProgramError != "" || form.DegreeError != "" || form.VersionError != "" {
			audit.Audit(r.Context(), audit.EventAccountRegister, audit.OutcomeFailure, 0, audit.Reason("invalid_form"))
			status = http.StatusUnprocessableEntity
		} else {
			err := c.identity.Register(r.Context(), form.Name, form.Email, r.PostForm.Get("password"), form.ProgramID, form.Degree, form.Version)
			switch {
			case errors.Is(err, model.ErrEmailExists):
				form.EmailError = err.Error()
				status = http.StatusUnprocessableEntity
			case err != nil:
				c.serverError(w, err)
				return
			default:
				flash(w, "registration-submitted")
				http.Redirect(w, r, urls.RegisterPath, http.StatusSeeOther)
				return
			}
		}

	}
	c.renderStatus(w, "register", false, data, status)
}

// Confirm by POST so mail scanners cannot consume links.
func (c *Handler) Token(w http.ResponseWriter, r *http.Request) {

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	kind, title := "reset", "Passwort zurücksetzen"
	if r.PathValue("tokenKind") == "verify" {
		kind, title = "verify", "E-Mail-Adresse bestätigen"
	}
	formKind := kind
	if kind == "verify" {
		formKind = "confirm"
	}
	page := view.Page{Title: title, Active: "forgot", Token: view.TokenPage{Kind: formKind, Value: r.URL.Query().Get("token")}}
	if r.Method != http.MethodPost && takeFlash(w) == "account-token-"+kind {
		page.Token.Done = true
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		page.Token.Value = r.PostForm.Get("token")
		password := r.PostForm.Get("password")
		if kind == "reset" {
			page.Token.Error = model.PasswordError(password)
		}
		if page.Token.Error == "" {
			err := c.identity.ConsumeToken(r.Context(), page.Token.Value, kind, password)
			switch {
			case errors.Is(err, model.ErrToken), errors.Is(err, model.ErrEmailExists):
				page.Token.Error = err.Error()
			case err != nil:
				c.serverError(w, err)
				return
			default:
				flash(w, "account-token-"+kind)
				http.Redirect(w, r, r.URL.Path, http.StatusSeeOther)
				return
			}
		}
		if page.Token.Error != "" {
			status = http.StatusUnprocessableEntity
		}
	}
	c.renderStatus(w, "token", false, page, status)
}
